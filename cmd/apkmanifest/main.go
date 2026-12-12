// Command apkmanifest patches the binary AndroidManifest.xml of an APK built
// by `fyne package` (fyne tools v1.7.5) for release: it raises
// android:targetSdkVersion, checks android:minSdkVersion, and turns
// android:debuggable off. fyne package hard-codes targetSdkVersion 29 and
// debuggable=true and rejects a hand-written <uses-sdk>, so this is done
// after the build. META-INF/ is dropped; sign the output afterwards.
//
// Usage:
//
//	apkmanifest -in fyne.apk -out patched.apk [-target-sdk 35] [-min-sdk 21]
package main

import (
	"archive/zip"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const usage = `usage:
  apkmanifest -in fyne.apk -out patched.apk [-target-sdk 35] [-min-sdk 21]
`

// errUsage marks a command-line mistake (exit status 2).
var errUsage = errors.New("usage error")

func main() {
	err := run(os.Args[1:], os.Stderr)
	if err == nil {
		return
	}
	fmt.Fprintln(os.Stderr, "apkmanifest:", err)
	if errors.Is(err, errUsage) {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	os.Exit(1)
}

func run(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("apkmanifest", flag.ContinueOnError)
	fs.SetOutput(stderr)
	in := fs.String("in", "", "input APK (from fyne package)")
	out := fs.String("out", "", "output APK (unsigned)")
	target := fs.Uint("target-sdk", 35, "targetSdkVersion to set")
	minSDK := fs.Uint("min-sdk", 21, "minSdkVersion the manifest must already have")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%w: unexpected arguments %v", errUsage, fs.Args())
	}
	if *in == "" || *out == "" {
		return fmt.Errorf("%w: -in and -out are required", errUsage)
	}
	if *target == 0 || *target > 1000 || *minSDK == 0 || *minSDK > *target {
		return fmt.Errorf("%w: need 0 < -min-sdk <= -target-sdk <= 1000", errUsage)
	}
	same, err := samePath(*in, *out)
	if err != nil {
		return err
	}
	if same {
		return fmt.Errorf("%w: -in and -out must be different files", errUsage)
	}
	want := Want{TargetSDK: uint32(*target), MinSDK: uint32(*minSDK)}

	zr, err := zip.OpenReader(*in)
	if err != nil {
		return fmt.Errorf("open %s: %w", *in, err)
	}
	defer zr.Close()

	manifest, err := readManifest(&zr.Reader)
	if err != nil {
		return err
	}
	patched, rep, err := PatchManifest(manifest, want)
	if err != nil {
		return fmt.Errorf("%s: %w", manifestName, err)
	}
	if err := writeAtomic(*out, func(w io.Writer) error { return Rewrite(&zr.Reader, w, patched) }); err != nil {
		return err
	}
	_, err = fmt.Fprintln(stderr, rep)
	return err
}

// samePath reports whether a and b name the same file, either textually or
// (when both exist) on disk.
func samePath(a, b string) (bool, error) {
	absA, err := filepath.Abs(a)
	if err != nil {
		return false, err
	}
	absB, err := filepath.Abs(b)
	if err != nil {
		return false, err
	}
	if absA == absB {
		return true, nil
	}
	sa, errA := os.Stat(a)
	sb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(sa, sb), nil
}

// writeAtomic writes path+".tmp" with fill, then renames it over path. The
// temporary file is removed on any failure.
func writeAtomic(path string, fill func(io.Writer) error) (err error) {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("create %s: %w", tmp, err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			if rerr := os.Remove(tmp); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
				err = errors.Join(err, rerr)
			}
		}
	}()
	if err = fill(f); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", tmp, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	if err = os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename %s: %w", tmp, err)
	}
	return nil
}
