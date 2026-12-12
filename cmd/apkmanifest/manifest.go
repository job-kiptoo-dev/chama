package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// Binary XML (AXML) constants from AOSP ResourceTypes.h.
const (
	chunkXML          = 0x0003
	chunkResourceMap  = 0x0180
	chunkStartElement = 0x0102

	chunkHeaderLen   = 8  // type u16, headerSize u16, size u32
	startElemExtLen  = 20 // ResXMLTree_attrExt
	minAttrLen       = 20 // ResXMLTree_attribute
	attrDataTypeOff  = 15 // Res_value.dataType within an attribute
	attrDataOff      = 16 // Res_value.data within an attribute
	typeIntDec       = 0x10
	typeIntBoolean   = 0x12
	resTargetSDK     = 0x01010270 // android:targetSdkVersion
	resMinSDK        = 0x0101020c // android:minSdkVersion
	resDebuggable    = 0x0101000f // android:debuggable
	maxManifestBytes = 1 << 20
)

var (
	// errMalformed means the bytes are not a well-formed binary XML file.
	errMalformed = errors.New("malformed binary XML")
	// errUnexpected means the XML is well formed but not what fyne produces.
	errUnexpected = errors.New("unexpected manifest")
)

// Want is the patched manifest's required SDK levels.
type Want struct {
	TargetSDK uint32
	MinSDK    uint32
}

// Report describes what PatchManifest found and changed.
type Report struct {
	OldTargetSDK  uint32
	TargetSDK     uint32
	MinSDK        uint32
	HasDebuggable bool
	OldDebuggable bool // only meaningful when HasDebuggable
}

// String is the one-line summary printed by the command.
func (r Report) String() string {
	dbg := "debuggable absent"
	if r.HasDebuggable {
		dbg = fmt.Sprintf("debuggable %t -> false", r.OldDebuggable)
	}
	return fmt.Sprintf("AndroidManifest.xml: targetSdkVersion %d -> %d, minSdkVersion %d, %s",
		r.OldTargetSDK, r.TargetSDK, r.MinSDK, dbg)
}

type chunk struct {
	off, headerSize, size int
	typ                   uint16
}

// PatchManifest sets android:targetSdkVersion to want.TargetSDK and
// android:debuggable (if present) to false in a binary AndroidManifest.xml.
// android:minSdkVersion must already equal want.MinSDK. The input is not
// modified; the output has the same length. Patching is idempotent.
func PatchManifest(axml []byte, want Want) ([]byte, Report, error) {
	var rep Report
	if len(axml) > maxManifestBytes {
		return nil, rep, fmt.Errorf("%w: %d bytes is larger than %d", errMalformed, len(axml), maxManifestBytes)
	}
	chunks, err := walkChunks(axml)
	if err != nil {
		return nil, rep, err
	}
	resMap, err := resourceMap(axml, chunks)
	if err != nil {
		return nil, rep, err
	}

	// Offsets of matching attributes, by resource ID.
	found := map[uint32][]int{}
	for _, c := range chunks {
		if c.typ != chunkStartElement {
			continue
		}
		attrs, err := elementAttrs(axml, c)
		if err != nil {
			return nil, rep, err
		}
		for _, a := range attrs {
			name := le32(axml, a+4)
			if uint64(name) >= uint64(len(resMap)) {
				continue // attribute without a resource ID (e.g. package)
			}
			switch id := resMap[name]; id {
			case resTargetSDK, resMinSDK, resDebuggable:
				found[id] = append(found[id], a)
			}
		}
	}

	target, err := single(axml, found[resTargetSDK], "targetSdkVersion", typeIntDec)
	if err != nil {
		return nil, rep, err
	}
	minSDK, err := single(axml, found[resMinSDK], "minSdkVersion", typeIntDec)
	if err != nil {
		return nil, rep, err
	}
	if got := le32(axml, minSDK+attrDataOff); got != want.MinSDK {
		return nil, rep, fmt.Errorf("%w: minSdkVersion is %d, want %d", errUnexpected, got, want.MinSDK)
	}
	debug := -1
	switch dbg := found[resDebuggable]; len(dbg) {
	case 0:
	case 1:
		if debug, err = single(axml, dbg, "debuggable", typeIntBoolean); err != nil {
			return nil, rep, err
		}
	default:
		return nil, rep, fmt.Errorf("%w: %d debuggable attributes, want at most 1", errUnexpected, len(dbg))
	}

	out := append([]byte(nil), axml...)
	rep.OldTargetSDK = le32(axml, target+attrDataOff)
	rep.TargetSDK = want.TargetSDK
	rep.MinSDK = want.MinSDK
	binary.LittleEndian.PutUint32(out[target+attrDataOff:], want.TargetSDK)
	if debug >= 0 {
		rep.HasDebuggable = true
		rep.OldDebuggable = le32(axml, debug+attrDataOff) != 0
		binary.LittleEndian.PutUint32(out[debug+attrDataOff:], 0)
	}
	return out, rep, nil
}

// walkChunks validates the file header and returns every top-level chunk
// inside it.
func walkChunks(b []byte) ([]chunk, error) {
	if len(b) < chunkHeaderLen {
		return nil, fmt.Errorf("%w: %d bytes is too short", errMalformed, len(b))
	}
	if typ := le16(b, 0); typ != chunkXML {
		return nil, fmt.Errorf("%w: file type 0x%04x, want 0x%04x", errMalformed, typ, chunkXML)
	}
	if hs := le16(b, 2); hs != chunkHeaderLen {
		return nil, fmt.Errorf("%w: file header size %d, want %d", errMalformed, hs, chunkHeaderLen)
	}
	if size := le32(b, 4); uint64(size) != uint64(len(b)) {
		return nil, fmt.Errorf("%w: file size field %d, actual %d", errMalformed, size, len(b))
	}
	var chunks []chunk
	for off := chunkHeaderLen; off < len(b); {
		if len(b)-off < chunkHeaderLen {
			return nil, fmt.Errorf("%w: truncated chunk header at %d", errMalformed, off)
		}
		typ, hs, size := le16(b, off), int(le16(b, off+2)), le32(b, off+4)
		if hs < chunkHeaderLen || uint64(size) < uint64(hs) || uint64(size) > uint64(len(b)-off) {
			return nil, fmt.Errorf("%w: chunk 0x%04x at %d has header size %d, size %d", errMalformed, typ, off, hs, size)
		}
		chunks = append(chunks, chunk{off: off, headerSize: hs, size: int(size), typ: typ})
		off += int(size)
	}
	return chunks, nil
}

// resourceMap returns the resource IDs indexed by string-pool index.
func resourceMap(b []byte, chunks []chunk) ([]uint32, error) {
	var ids []uint32
	seen := false
	for _, c := range chunks {
		if c.typ != chunkResourceMap {
			continue
		}
		if seen {
			return nil, fmt.Errorf("%w: more than one resource map", errMalformed)
		}
		seen = true
		body := c.size - c.headerSize
		if body%4 != 0 {
			return nil, fmt.Errorf("%w: resource map size %d is not a multiple of 4", errMalformed, body)
		}
		for p := c.off + c.headerSize; p < c.off+c.size; p += 4 {
			ids = append(ids, le32(b, p))
		}
	}
	if !seen {
		return nil, fmt.Errorf("%w: no resource map", errMalformed)
	}
	return ids, nil
}

// elementAttrs returns the offset of each attribute of a start element.
func elementAttrs(b []byte, c chunk) ([]int, error) {
	end := c.off + c.size
	ext := c.off + c.headerSize
	if end-ext < startElemExtLen {
		return nil, fmt.Errorf("%w: start element at %d is too short", errMalformed, c.off)
	}
	attrStart, attrSize, attrCount := int(le16(b, ext+8)), int(le16(b, ext+10)), int(le16(b, ext+12))
	if attrCount == 0 {
		return nil, nil
	}
	if attrSize < minAttrLen {
		return nil, fmt.Errorf("%w: start element at %d has attribute size %d, want >= %d", errMalformed, c.off, attrSize, minAttrLen)
	}
	if attrStart < startElemExtLen {
		return nil, fmt.Errorf("%w: start element at %d has attribute start %d inside its header", errMalformed, c.off, attrStart)
	}
	// Division, not multiplication, so the bound cannot overflow a 32-bit
	// int; attrSize >= minAttrLen > 0. first cannot overflow: len(b) is
	// capped at maxManifestBytes and attrStart is a u16.
	first := ext + attrStart
	if first > end || attrCount > (end-first)/attrSize {
		return nil, fmt.Errorf("%w: attributes of start element at %d run past the chunk", errMalformed, c.off)
	}
	offs := make([]int, attrCount)
	for i := range offs {
		offs[i] = first + i*attrSize
	}
	return offs, nil
}

// single requires exactly one attribute offset with the given data type.
func single(b []byte, offs []int, name string, dataType byte) (int, error) {
	if len(offs) != 1 {
		return 0, fmt.Errorf("%w: %d %s attributes, want exactly 1", errUnexpected, len(offs), name)
	}
	if got := b[offs[0]+attrDataTypeOff]; got != dataType {
		return 0, fmt.Errorf("%w: %s has data type 0x%02x, want 0x%02x", errUnexpected, name, got, dataType)
	}
	return offs[0], nil
}

func le16(b []byte, off int) uint16 { return binary.LittleEndian.Uint16(b[off:]) }
func le32(b []byte, off int) uint32 { return binary.LittleEndian.Uint32(b[off:]) }
