package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// madeUpBackup writes a backup whose entries are listed as given.
func madeUpBackup(t *testing.T, entries []tar.Header, bodies map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	man := `{"format":1,"database":"external"}`
	all := append([]tar.Header{{Name: "manifest.json", Typeflag: tar.TypeReg, Mode: 0o600, Size: int64(len(man))}}, entries...)
	bodies["manifest.json"] = man
	for _, h := range all {
		h.ModTime = time.Now()
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(bodies[h.Name]))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(bodies[h.Name])); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	p := filepath.Join(t.TempDir(), "made-up.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// A backup cannot write outside the data folder through a link it made
// itself: modules/l -> /outside, then modules/l/x.
func TestRestoreDoesNotFollowLinksOut(t *testing.T) {
	outside := t.TempDir()
	for _, c := range []struct {
		name    string
		entries []tar.Header
		fails   bool
	}{
		{"absolute link", []tar.Header{
			{Name: "modules/l", Typeflag: tar.TypeSymlink, Linkname: outside},
			{Name: "modules/l/x", Typeflag: tar.TypeReg, Mode: 0o600},
		}, true},
		{"relative link", []tar.Header{
			{Name: "modules/l", Typeflag: tar.TypeSymlink, Linkname: "../../../../../../../../../../.." + outside},
			{Name: "modules/l/x", Typeflag: tar.TypeReg, Mode: 0o600},
		}, true},
		{"the folder is a link", []tar.Header{
			{Name: "media", Typeflag: tar.TypeSymlink, Linkname: outside},
			{Name: "media/x", Typeflag: tar.TypeReg, Mode: 0o600},
		}, true},
		{"a file over a link", []tar.Header{
			{Name: "userdata/x", Typeflag: tar.TypeSymlink, Linkname: filepath.Join(outside, "x")},
			{Name: "userdata/x", Typeflag: tar.TypeReg, Mode: 0o600},
		}, false},
		{"a path that leaves", []tar.Header{
			{Name: "userdata/a", Typeflag: tar.TypeReg, Mode: 0o600},
			{Name: "userdata/../../x", Typeflag: tar.TypeReg, Mode: 0o600},
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "data")
			_, _, err := Restore(madeUpBackup(t, c.entries, map[string]string{c.entries[1].Name: "written"}), data)
			for _, p := range []string{filepath.Join(outside, "x"), filepath.Join(filepath.Dir(data), "x")} {
				if _, serr := os.Stat(p); serr == nil {
					t.Fatalf("the backup wrote outside the data folder (restore error: %v)", err)
				}
			}
			if (err != nil) != c.fails {
				t.Fatalf("restore error: %v", err)
			}
		})
	}
}

// What is not part of a backup of this program is passed over: a device, a
// file of a later version.
func TestRestorePassesOver(t *testing.T) {
	data := t.TempDir()
	if _, _, err := Restore(madeUpBackup(t, []tar.Header{
		{Name: "modules/pipe", Typeflag: tar.TypeFifo, Mode: 0o600},
		{Name: "later/thing", Typeflag: tar.TypeReg, Mode: 0o600},
		{Name: "modules/shop/", Typeflag: tar.TypeDir, Mode: 0o755},
	}, map[string]string{"later/thing": "x"}), data); err != nil {
		t.Fatal(err)
	}
	for name, there := range map[string]bool{"modules/pipe": false, "later": false, "modules/shop": true} {
		if _, err := os.Lstat(filepath.Join(data, name)); (err == nil) != there {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A damaged backup, or a file that is none, changes nothing.
func TestRestoreOfADamagedBackup(t *testing.T) {
	whole := madeUpBackup(t, []tar.Header{{Name: "userdata/ws1.db", Typeflag: tar.TypeReg, Mode: 0o600}}, map[string]string{"userdata/ws1.db": strings.Repeat("rows ", 1<<16)})
	raw, err := os.ReadFile(whole)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"cut short": raw[:len(raw)-40], "not an archive": []byte("hello"), "empty": {}} {
		data := t.TempDir()
		write(t, filepath.Join(data, "userdata", "ws1.db"), "now")
		file := filepath.Join(t.TempDir(), "b.tar.gz")
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, aside, err := Restore(file, data); err == nil || aside != "" {
			t.Errorf("%s: %v, moved to %q", name, err, aside)
		}
		if read(t, filepath.Join(data, "userdata", "ws1.db")) != "now" {
			t.Errorf("%s: something was changed", name)
		}
	}
	if _, _, err := Restore(filepath.Join(t.TempDir(), "none.tar.gz"), t.TempDir()); err == nil {
		t.Error("a file that is not there")
	}
}

// Two restores within a second keep what they replaced apart.
func TestRestoredTwice(t *testing.T) {
	data := t.TempDir()
	file := madeUpBackup(t, []tar.Header{{Name: "userdata/ws1.db", Typeflag: tar.TypeReg, Mode: 0o600}}, map[string]string{"userdata/ws1.db": "rows"})
	seen := map[string]bool{}
	for range 3 {
		_, aside, err := Restore(file, data)
		if err != nil || seen[aside] {
			t.Fatalf("%q, seen before: %v, %v", aside, seen[aside], err)
		}
		seen[aside] = true
	}
}
