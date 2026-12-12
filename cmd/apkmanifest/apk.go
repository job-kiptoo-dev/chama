package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
)

const (
	manifestName  = "AndroidManifest.xml"
	dexName       = "classes.dex"
	resourcesName = "resources.arsc"
	metaInfPrefix = "META-INF/"
	flagDataDesc  = 0x8 // general purpose bit 3: sizes follow in a data descriptor
)

var errBadAPK = errors.New("unexpected APK layout")

// findManifest returns the single AndroidManifest.xml entry of in.
func findManifest(in *zip.Reader) (*zip.File, error) {
	var found *zip.File
	for _, f := range in.File {
		if f.Name != manifestName {
			continue
		}
		if found != nil {
			return nil, fmt.Errorf("%w: more than one %s", errBadAPK, manifestName)
		}
		found = f
	}
	if found == nil {
		return nil, fmt.Errorf("%w: no %s", errBadAPK, manifestName)
	}
	return found, nil
}

// readManifest returns the contents of the APK's AndroidManifest.xml.
func readManifest(in *zip.Reader) ([]byte, error) {
	f, err := findManifest(in)
	if err != nil {
		return nil, err
	}
	if f.UncompressedSize64 > maxManifestBytes {
		return nil, fmt.Errorf("%w: %s is %d bytes", errBadAPK, manifestName, f.UncompressedSize64)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", manifestName, err)
	}
	data, rerr := io.ReadAll(io.LimitReader(rc, maxManifestBytes+1))
	if cerr := rc.Close(); cerr != nil && rerr == nil {
		rerr = cerr
	}
	if rerr != nil {
		return nil, fmt.Errorf("read %s: %w", manifestName, rerr)
	}
	return data, nil
}

// Rewrite copies the APK in to out with AndroidManifest.xml replaced by
// manifest (stored, uncompressed) and every META-INF/ entry dropped, so the
// result is unsigned. Other entries are copied byte for byte, keeping their
// compression method.
func Rewrite(in *zip.Reader, out io.Writer, manifest []byte) error {
	if err := checkLayout(in); err != nil {
		return err
	}
	zw := zip.NewWriter(out)
	for _, f := range in.File {
		switch {
		case strings.HasPrefix(f.Name, metaInfPrefix):
			continue
		case f.Name == manifestName:
			if err := writeStored(zw, f.FileHeader, manifest); err != nil {
				return err
			}
		default:
			if err := zw.Copy(f); err != nil {
				return fmt.Errorf("copy %s: %w", f.Name, err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("finish zip: %w", err)
	}
	return nil
}

func checkLayout(in *zip.Reader) error {
	seen := make(map[string]bool, len(in.File))
	for _, f := range in.File {
		if seen[f.Name] {
			return fmt.Errorf("%w: duplicate entry %s", errBadAPK, f.Name)
		}
		seen[f.Name] = true
		if f.Name == resourcesName && f.Method != zip.Store {
			// Android requires resources.arsc uncompressed (targetSdk 30+).
			return fmt.Errorf("%w: %s is compressed (method %d)", errBadAPK, resourcesName, f.Method)
		}
	}
	if _, err := findManifest(in); err != nil {
		return err
	}
	if !seen[dexName] {
		return fmt.Errorf("%w: no %s", errBadAPK, dexName)
	}
	return nil
}

// writeStored writes data as an uncompressed entry with sizes and CRC in the
// local header (no data descriptor).
func writeStored(zw *zip.Writer, orig zip.FileHeader, data []byte) error {
	fh := zip.FileHeader{
		Name:               orig.Name,
		Comment:            orig.Comment,
		Modified:           orig.Modified,
		ModifiedTime:       orig.ModifiedTime,
		ModifiedDate:       orig.ModifiedDate,
		Method:             zip.Store,
		Flags:              orig.Flags &^ flagDataDesc,
		CRC32:              crc32.ChecksumIEEE(data),
		CompressedSize64:   uint64(len(data)),
		UncompressedSize64: uint64(len(data)),
	}
	w, err := zw.CreateRaw(&fh)
	if err != nil {
		return fmt.Errorf("create %s: %w", orig.Name, err)
	}
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("write %s: %w", orig.Name, err)
	}
	return nil
}
