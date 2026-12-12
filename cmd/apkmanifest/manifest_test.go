package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"strings"
	"testing"
)

var want = Want{TargetSDK: 35, MinSDK: 21}

// testAttr is one attribute. id 0 means "no resource ID" (name index past
// the resource map), like the plain package attribute.
type testAttr struct {
	id   uint32
	typ  byte
	data uint32
}

type axmlBuilder struct {
	noResMap bool
	attrSize uint16 // 0 means 20
	elems    [][]testAttr
}

func le16b(v uint16) []byte { return binary.LittleEndian.AppendUint16(nil, v) }
func le32b(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func chunkBytes(typ, headerSize uint16, header, body []byte) []byte {
	var b []byte
	b = append(b, le16b(typ)...)
	b = append(b, le16b(headerSize)...)
	b = append(b, le32b(uint32(8+len(header)+len(body)))...)
	b = append(b, header...)
	return append(b, body...)
}

func (ab axmlBuilder) build() []byte {
	attrSize := ab.attrSize
	if attrSize == 0 {
		attrSize = 20
	}
	// Resource map: every distinct id in first-use order.
	var ids []uint32
	index := map[uint32]uint32{}
	for _, e := range ab.elems {
		for _, a := range e {
			if _, ok := index[a.id]; a.id != 0 && !ok {
				index[a.id] = uint32(len(ids))
				ids = append(ids, a.id)
			}
		}
	}

	var body []byte
	// A stand-in string pool chunk: the patcher skips unknown chunk types.
	body = append(body, chunkBytes(0x0001, 28, make([]byte, 20), nil)...)
	if !ab.noResMap {
		var m []byte
		for _, id := range ids {
			m = append(m, le32b(id)...)
		}
		body = append(body, chunkBytes(chunkResourceMap, 8, nil, m)...)
	}
	for _, e := range ab.elems {
		header := append(le32b(1), le32b(0xFFFFFFFF)...) // line, comment
		var ext []byte
		ext = append(ext, le32b(0xFFFFFFFF)...) // ns
		ext = append(ext, le32b(0)...)          // name
		ext = append(ext, le16b(20)...)         // attrStart
		ext = append(ext, le16b(attrSize)...)
		ext = append(ext, le16b(uint16(len(e)))...)
		ext = append(ext, make([]byte, 6)...) // id, class, style indexes
		for _, a := range e {
			name := uint32(1000)
			if a.id != 0 {
				name = index[a.id]
			}
			attr := make([]byte, max(int(attrSize), minAttrLen))
			binary.LittleEndian.PutUint32(attr[0:], 0)
			binary.LittleEndian.PutUint32(attr[4:], name)
			binary.LittleEndian.PutUint32(attr[8:], 0xFFFFFFFF)
			binary.LittleEndian.PutUint16(attr[12:], 8)
			attr[attrDataTypeOff] = a.typ
			binary.LittleEndian.PutUint32(attr[attrDataOff:], a.data)
			ext = append(ext, attr[:attrSize]...)
		}
		body = append(body, chunkBytes(chunkStartElement, 16, header, ext)...)
		body = append(body, chunkBytes(0x0103, 16, header, make([]byte, 8))...) // end element
	}
	return chunkBytes(chunkXML, 8, nil, body)
}

var (
	attrPackage  = testAttr{0, 0x03, 7}
	attrTarget29 = testAttr{resTargetSDK, typeIntDec, 29}
	attrMin21    = testAttr{resMinSDK, typeIntDec, 21}
	attrDebugOn  = testAttr{resDebuggable, typeIntBoolean, 0xFFFFFFFF}
	attrLabel    = testAttr{0x01010001, 0x03, 2}
)

func goodBuilder() axmlBuilder {
	return axmlBuilder{elems: [][]testAttr{
		{attrPackage, {0x0101021b, typeIntDec, 3}},
		{attrMin21, attrTarget29},
		{attrLabel, attrDebugOn},
	}}
}

func TestPatchManifestHappyPath(t *testing.T) {
	in := goodBuilder().build()
	orig := append([]byte(nil), in...)
	out, rep, err := PatchManifest(in, want)
	if err != nil {
		t.Fatalf("PatchManifest: %v", err)
	}
	if !bytes.Equal(in, orig) {
		t.Error("input was modified")
	}
	if len(out) != len(in) {
		t.Fatalf("len = %d, want %d", len(out), len(in))
	}
	wantRep := Report{OldTargetSDK: 29, TargetSDK: 35, MinSDK: 21, HasDebuggable: true, OldDebuggable: true}
	if rep != wantRep {
		t.Errorf("report = %+v, want %+v", rep, wantRep)
	}
	if got := rep.String(); got != "AndroidManifest.xml: targetSdkVersion 29 -> 35, minSdkVersion 21, debuggable true -> false" {
		t.Errorf("summary = %q", got)
	}
	expected := axmlBuilder{elems: [][]testAttr{
		{attrPackage, {0x0101021b, typeIntDec, 3}},
		{attrMin21, {resTargetSDK, typeIntDec, 35}},
		{attrLabel, {resDebuggable, typeIntBoolean, 0}},
	}}.build()
	if !bytes.Equal(out, expected) {
		t.Error("output differs from the expected patched manifest")
	}
}

func TestPatchManifestNoDebuggable(t *testing.T) {
	in := axmlBuilder{elems: [][]testAttr{{attrMin21, attrTarget29}, {attrLabel}}}.build()
	out, rep, err := PatchManifest(in, want)
	if err != nil {
		t.Fatalf("PatchManifest: %v", err)
	}
	if rep.HasDebuggable || rep.TargetSDK != 35 {
		t.Errorf("report = %+v", rep)
	}
	if !strings.HasSuffix(rep.String(), "debuggable absent") {
		t.Errorf("summary = %q", rep.String())
	}
	if len(out) != len(in) {
		t.Errorf("len changed")
	}
}

func TestPatchManifestIdempotent(t *testing.T) {
	once, _, err := PatchManifest(goodBuilder().build(), want)
	if err != nil {
		t.Fatal(err)
	}
	twice, rep, err := PatchManifest(once, want)
	if err != nil {
		t.Fatalf("second patch: %v", err)
	}
	if !bytes.Equal(once, twice) {
		t.Error("second patch changed the output")
	}
	if rep.OldTargetSDK != 35 || rep.OldDebuggable {
		t.Errorf("second report = %+v", rep)
	}
}

func TestPatchManifestErrors(t *testing.T) {
	with := func(elems ...[]testAttr) []byte { return axmlBuilder{elems: elems}.build() }
	mutate := func(f func(b []byte) []byte) []byte { return f(goodBuilder().build()) }
	tests := []struct {
		name string
		in   []byte
		want error
	}{
		{"empty", nil, errMalformed},
		{"short", []byte{3, 0, 8}, errMalformed},
		{"wrong file type", mutate(func(b []byte) []byte { b[0] = 2; return b }), errMalformed},
		{"wrong file header size", mutate(func(b []byte) []byte { b[2] = 16; return b }), errMalformed},
		{"size field too big", mutate(func(b []byte) []byte { b[4]++; return b }), errMalformed},
		{"trailing byte", mutate(func(b []byte) []byte {
			b = append(b, 0)
			binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
			return b
		}), errMalformed},
		{"chunk header size below 8", mutate(func(b []byte) []byte { b[8+2] = 4; return b }), errMalformed},
		{"chunk size below header size", mutate(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[8+4:], 16)
			return b
		}), errMalformed},
		{"chunk past end", mutate(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[8+4:], uint32(len(b)))
			return b
		}), errMalformed},
		{"no resource map", axmlBuilder{noResMap: true, elems: goodBuilder().elems}.build(), errMalformed},
		{"attribute size below 20", axmlBuilder{attrSize: 16, elems: goodBuilder().elems}.build(), errMalformed},
		{"target missing", with([]testAttr{attrMin21}), errUnexpected},
		{"target twice", with([]testAttr{attrMin21, attrTarget29}, []testAttr{attrTarget29}), errUnexpected},
		{"target wrong type", with([]testAttr{attrMin21, {resTargetSDK, 0x03, 29}}), errUnexpected},
		{"min missing", with([]testAttr{attrTarget29}), errUnexpected},
		{"min twice", with([]testAttr{attrMin21, attrTarget29}, []testAttr{attrMin21}), errUnexpected},
		{"min wrong type", with([]testAttr{{resMinSDK, 0x11, 21}, attrTarget29}), errUnexpected},
		{"min not wanted value", with([]testAttr{{resMinSDK, typeIntDec, 23}, attrTarget29}), errUnexpected},
		{"debuggable twice", with([]testAttr{attrMin21, attrTarget29, attrDebugOn}, []testAttr{attrDebugOn}), errUnexpected},
		{"debuggable wrong type", with([]testAttr{attrMin21, attrTarget29, {resDebuggable, typeIntDec, 1}}), errUnexpected},
		{"too large", make([]byte, maxManifestBytes+1), errMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := PatchManifest(tt.in, want)
			if !errors.Is(err, tt.want) {
				t.Errorf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestPatchManifestAttrsPastChunk(t *testing.T) {
	b := goodBuilder().build()
	// Find the first start element and inflate its attribute count.
	chunks, err := walkChunks(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chunks {
		if c.typ == chunkStartElement {
			binary.LittleEndian.PutUint16(b[c.off+c.headerSize+12:], 50)
			break
		}
	}
	if _, _, err := PatchManifest(b, want); !errors.Is(err, errMalformed) {
		t.Errorf("err = %v, want errMalformed", err)
	}
}

func TestPatchManifestHugeAttrCountAndSize(t *testing.T) {
	// 65535*65535 wraps negative in a 32-bit int; must error, not panic.
	b := goodBuilder().build()
	chunks, err := walkChunks(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chunks {
		if c.typ == chunkStartElement {
			ext := c.off + c.headerSize
			binary.LittleEndian.PutUint16(b[ext+10:], 65535) // attrSize
			binary.LittleEndian.PutUint16(b[ext+12:], 65535) // attrCount
			break
		}
	}
	if _, _, err := PatchManifest(b, want); !errors.Is(err, errMalformed) {
		t.Errorf("err = %v, want errMalformed", err)
	}
}

func TestPatchManifestAttrStartInsideHeader(t *testing.T) {
	b := goodBuilder().build()
	chunks, err := walkChunks(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range chunks {
		if c.typ == chunkStartElement {
			binary.LittleEndian.PutUint16(b[c.off+c.headerSize+8:], startElemExtLen-1)
			break
		}
	}
	if _, _, err := PatchManifest(b, want); !errors.Is(err, errMalformed) {
		t.Errorf("err = %v, want errMalformed", err)
	}
}

func readFixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/fyne-1.7.5-AndroidManifest.bin")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return b
}

func TestPatchManifestFyneFixture(t *testing.T) {
	in := readFixture(t)
	out, rep, err := PatchManifest(in, want)
	if err != nil {
		t.Fatalf("PatchManifest: %v", err)
	}
	wantRep := Report{OldTargetSDK: 29, TargetSDK: 35, MinSDK: 21, HasDebuggable: true, OldDebuggable: true}
	if rep != wantRep {
		t.Errorf("report = %+v, want %+v", rep, wantRep)
	}
	if len(out) != len(in) {
		t.Fatalf("len = %d, want %d", len(out), len(in))
	}
	diffWords := 0
	for i := 0; i < len(in); i += 4 {
		if !bytes.Equal(in[i:i+4], out[i:i+4]) {
			diffWords++
		}
	}
	if diffWords != 2 {
		t.Errorf("%d 4-byte words differ, want 2", diffWords)
	}
	again, rep2, err := PatchManifest(out, want)
	if err != nil {
		t.Fatalf("re-patch: %v", err)
	}
	if !bytes.Equal(again, out) || rep2.OldTargetSDK != 35 || rep2.OldDebuggable {
		t.Errorf("re-patch not idempotent: %+v", rep2)
	}
}

func TestPatchManifestNeverPanics(t *testing.T) {
	fixture := readFixture(t)
	for n := 0; n < len(fixture); n++ {
		if _, _, err := PatchManifest(fixture[:n], want); err == nil {
			t.Fatalf("truncated to %d bytes: no error", n)
		}
	}
	// Truncation with a consistent size field still must not panic.
	for n := 8; n < len(fixture); n += 7 {
		b := append([]byte(nil), fixture[:n]...)
		binary.LittleEndian.PutUint32(b[4:], uint32(n))
		_, _, _ = PatchManifest(b, want)
	}
	r := rand.New(rand.NewSource(1))
	for i := 0; i < 2000; i++ {
		b := append([]byte(nil), fixture...)
		for j := 0; j < 1+r.Intn(8); j++ {
			b[r.Intn(len(b))] = byte(r.Intn(256))
		}
		_, _, _ = PatchManifest(b, want)
		garbage := make([]byte, r.Intn(256))
		r.Read(garbage)
		_, _, _ = PatchManifest(garbage, want)
	}
}

func FuzzPatchManifest(f *testing.F) {
	f.Add(goodBuilder().build())
	if b, err := os.ReadFile("testdata/fyne-1.7.5-AndroidManifest.bin"); err == nil {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		out, _, err := PatchManifest(b, want)
		if err == nil && len(out) != len(b) {
			t.Fatalf("len %d -> %d", len(b), len(out))
		}
	})
}
