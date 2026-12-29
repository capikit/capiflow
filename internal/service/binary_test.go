package service

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// The new binary takes the place of the one that was there, and stays; the
// same one again changes nothing, so the service is not restarted for it.
func TestCopyBinary(t *testing.T) {
	dir := t.TempDir()
	self := filepath.Join(dir, "build")
	in := &Installer{Layout: Layout{Prefix: filepath.Join(dir, "opt")}, Options: Options{Out: io.Discard}}
	if in.Bin() != filepath.Join(dir, "opt", "bin", "capiflow") {
		t.Fatalf("bin: %s", in.Bin())
	}
	if err := os.MkdirAll(filepath.Dir(in.Bin()), 0o755); err != nil {
		t.Fatal(err)
	}
	copied := func(build string, changed bool) {
		t.Helper()
		if err := os.WriteFile(self, []byte(build), 0o644); err != nil {
			t.Fatal(err)
		}
		in.changed = false
		if err := in.copyBinary(self); err != nil || in.changed != changed {
			t.Errorf("%s: changed %v, want %v (%v)", build, in.changed, changed, err)
		}
		if b, err := os.ReadFile(in.Bin()); err != nil || string(b) != build {
			t.Errorf("%s: installed %q %v", build, b, err)
		}
		if fi, err := os.Stat(in.Bin()); err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("%s: it does not run: %v", build, err)
		}
	}
	copied("first", true)
	copied("second", true)
	copied("second", false)

	// Installing with the installed binary itself.
	in.changed = false
	if err := in.copyBinary(in.Bin()); err != nil || in.changed {
		t.Errorf("itself: changed %v (%v)", in.changed, err)
	}
	if err := in.copyBinary(filepath.Join(dir, "none")); err == nil {
		t.Error("copied a binary that is not there")
	}
	if left, _ := os.ReadDir(filepath.Dir(in.Bin())); len(left) != 1 {
		t.Errorf("files left behind: %v", left)
	}
}

// The link on the PATH points to the binary; a file somebody else put there
// is left alone.
func TestLink(t *testing.T) {
	dir := t.TempDir()
	in := &Installer{Layout: Layout{Prefix: filepath.Join(dir, "opt"), Link: filepath.Join(dir, "capiflow")}, Options: Options{Out: io.Discard}}
	for range 2 {
		if err := in.link(t.Context()); err != nil {
			t.Fatal(err)
		}
		if to, err := os.Readlink(in.Link); err != nil || to != in.Bin() {
			t.Errorf("the link leads to %q %v", to, err)
		}
	}
	// One left by an installation in another place.
	if err := os.Remove(in.Link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone"), in.Link); err != nil {
		t.Fatal(err)
	}
	if err := in.link(t.Context()); err != nil {
		t.Fatal(err)
	}
	if to, _ := os.Readlink(in.Link); to != in.Bin() {
		t.Errorf("an old link still leads to %q", to)
	}
	if err := os.Remove(in.Link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Link, []byte("mine"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := in.link(t.Context()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(in.Link); string(b) != "mine" {
		t.Errorf("somebody's file was replaced: %q", b)
	}
}
