package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunUsageErrors(t *testing.T) {
	dir := t.TempDir()
	apk := filepath.Join(dir, "in.apk")
	tests := []struct {
		name string
		args []string
	}{
		{"no flags", nil},
		{"missing out", []string{"-in", apk}},
		{"missing in", []string{"-out", apk}},
		{"unknown flag", []string{"-in", apk, "-out", apk + "2", "-x"}},
		{"extra args", []string{"-in", apk, "-out", apk + "2", "extra"}},
		{"in equals out", []string{"-in", apk, "-out", apk}},
		{"in equals out after cleaning", []string{"-in", apk, "-out", filepath.Join(dir, ".", "in.apk")}},
		{"min above target", []string{"-in", apk, "-out", apk + "2", "-min-sdk", "36"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if err := run(tt.args, &stderr); !errors.Is(err, errUsage) {
				t.Errorf("err = %v, want errUsage", err)
			}
		})
	}
}

func TestRunPatchesAPK(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "fyne.apk")
	out := filepath.Join(dir, "patched.apk")
	f, err := os.Create(in)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range []testEntry{
		{"classes.dex", zip.Store, []byte("dex")},
		{"AndroidManifest.xml", zip.Store, readFixture(t)},
		{"META-INF/CERT.RSA", zip.Store, []byte("rsa")},
	} {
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
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	if err := run([]string{"-in", in, "-out", out}, &stderr); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := stderr.String(); got != "AndroidManifest.xml: targetSdkVersion 29 -> 35, minSdkVersion 21, debuggable true -> false\n" {
		t.Errorf("stderr = %q", got)
	}
	if _, err := os.Stat(out + ".tmp"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file left behind: %v", err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, metaInfPrefix) {
			t.Errorf("META-INF entry kept: %s", f.Name)
		}
	}
	m, err := readManifest(&zr.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, rep, err := PatchManifest(m, want); err != nil || rep.OldTargetSDK != 35 || rep.OldDebuggable {
		t.Errorf("output manifest not patched: %+v %v", rep, err)
	}
}

func TestRunFailureLeavesNoOutput(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "bad.apk")
	out := filepath.Join(dir, "patched.apk")
	if err := os.WriteFile(in, []byte("not a zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	err := run([]string{"-in", in, "-out", out}, &stderr)
	if err == nil || errors.Is(err, errUsage) {
		t.Fatalf("err = %v, want a non-usage error", err)
	}
	for _, p := range []string{out, out + ".tmp"} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists after failure", p)
		}
	}
}
