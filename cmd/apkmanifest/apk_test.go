package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"testing"
)

type testEntry struct {
	name   string
	method uint16
	data   []byte
}

func buildZip(t *testing.T, entries []testEntry) *zip.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: e.name, Method: e.method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	return zr
}

func apkEntries() []testEntry {
	return []testEntry{
		{"classes.dex", zip.Deflate, bytes.Repeat([]byte("dex\n"), 100)},
		{"lib/arm64-v8a/libChama.so", zip.Store, bytes.Repeat([]byte{0x7f, 'E', 'L', 'F'}, 300)},
		{"resources.arsc", zip.Store, []byte("arsc-bytes")},
		{"AndroidManifest.xml", zip.Store, []byte("old manifest")},
		{"META-INF/MANIFEST.MF", zip.Store, []byte("Manifest-Version: 1.0\n")},
		{"META-INF/CERT.SF", zip.Store, []byte("sf")},
		{"META-INF/CERT.RSA", zip.Store, []byte("rsa")},
	}
}

func readEntry(t *testing.T, f *zip.File) []byte {
	t.Helper()
	rc, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s: %v", f.Name, err)
	}
	return b
}

func rawEntry(t *testing.T, f *zip.File) []byte {
	t.Helper()
	r, err := f.OpenRaw()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRewrite(t *testing.T) {
	in := buildZip(t, apkEntries())
	newManifest := []byte("new manifest bytes")
	var out bytes.Buffer
	if err := Rewrite(in, &out, newManifest); err != nil {
		t.Fatalf("Rewrite: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatalf("output is not a zip: %v", err)
	}
	inByName := map[string]*zip.File{}
	for _, f := range in.File {
		inByName[f.Name] = f
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		switch f.Name {
		case "AndroidManifest.xml":
			if f.Method != zip.Store {
				t.Errorf("manifest method = %d, want Store", f.Method)
			}
			if f.Flags&flagDataDesc != 0 {
				t.Error("manifest uses a data descriptor")
			}
			if got := readEntry(t, f); !bytes.Equal(got, newManifest) {
				t.Errorf("manifest = %q", got)
			}
		default:
			orig := inByName[f.Name]
			if orig == nil {
				t.Errorf("unexpected entry %s", f.Name)
				continue
			}
			if f.Method != orig.Method || f.CRC32 != orig.CRC32 {
				t.Errorf("%s: method %d crc %08x, want %d %08x", f.Name, f.Method, f.CRC32, orig.Method, orig.CRC32)
			}
			if !bytes.Equal(rawEntry(t, f), rawEntry(t, orig)) {
				t.Errorf("%s: raw bytes differ", f.Name)
			}
		}
	}
	wantNames := []string{"classes.dex", "lib/arm64-v8a/libChama.so", "resources.arsc", "AndroidManifest.xml"}
	if len(names) != len(wantNames) {
		t.Fatalf("entries = %v, want %v", names, wantNames)
	}
	for i := range names {
		if names[i] != wantNames[i] {
			t.Errorf("entries = %v, want %v", names, wantNames)
			break
		}
	}
}

func TestRewriteRejectsLayout(t *testing.T) {
	replace := func(name string, e testEntry) []testEntry {
		var out []testEntry
		for _, x := range apkEntries() {
			if x.name == name {
				if e.name == "" {
					continue
				}
				x = e
			}
			out = append(out, x)
		}
		return out
	}
	tests := []struct {
		name    string
		entries []testEntry
	}{
		{"deflated resources.arsc", replace("resources.arsc", testEntry{"resources.arsc", zip.Deflate, []byte("arsc")})},
		{"no manifest", replace("AndroidManifest.xml", testEntry{})},
		{"two manifests", append(apkEntries(), testEntry{"AndroidManifest.xml", zip.Store, []byte("x")})},
		{"duplicate entry", append(apkEntries(), testEntry{"classes.dex", zip.Store, []byte("x")})},
		{"no classes.dex", replace("classes.dex", testEntry{})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Rewrite(buildZip(t, tt.entries), io.Discard, []byte("m"))
			if !errors.Is(err, errBadAPK) {
				t.Errorf("err = %v, want errBadAPK", err)
			}
		})
	}
}
