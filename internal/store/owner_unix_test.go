//go:build unix

package store

import (
	"os"
	"path/filepath"
	"testing"
)

// A new database file gets the owner of its folder, and one that is there is
// left alone.
func TestNewFileBelongsToTheFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shop.db")
	var uid, gid, calls int
	chown := func(_ string, u, g int) error { uid, gid, calls = u, g, calls+1; return nil }
	if err := newFileLike(path, chown); err != nil {
		t.Fatal(err)
	}
	if uid != os.Getuid() || gid != os.Getgid() {
		t.Errorf("given to %d:%d, want %d:%d", uid, gid, os.Getuid(), os.Getgid())
	}
	if err := os.WriteFile(path, []byte("rows"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := newFileLike(path, chown); err != nil || calls != 1 {
		t.Errorf("a file that is there: %v, %d changes of owner", err, calls)
	}
	if b, _ := os.ReadFile(path); string(b) != "rows" {
		t.Errorf("a file that is there was changed: %q", b)
	}
	if err := newFileLike(filepath.Join(path, "none", "shop.db"), chown); err == nil {
		t.Error("a folder that is not there gave no error")
	}
}
