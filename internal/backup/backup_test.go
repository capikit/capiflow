package backup

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeSnap copies files instead of running VACUUM INTO.
type fakeSnap struct{ db, ud string }

func (f fakeSnap) Database(_ context.Context, dst string) error {
	return copyFile(filepath.Join(f.db, "capiflow.db"), dst)
}
func (f fakeSnap) Workspaces() ([]string, error) { return []string{"ws1"}, nil }
func (f fakeSnap) Workspace(_ context.Context, ws, dst string) error {
	return copyFile(filepath.Join(f.ud, ws+".db"), dst)
}

func copyFile(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o600)
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreateListRestore(t *testing.T) {
	data := t.TempDir()
	in := func(name ...string) string { return filepath.Join(append([]string{data}, name...)...) }
	write(t, in("capiflow.db"), "db-v1")
	write(t, in("userdata", "ws1.db"), "rows-v1")
	write(t, in("acme", "cert"), "sealed")
	write(t, in("modules", "shop", "module.yaml"), "id: shop")
	write(t, in("media", "ws1", "logo.png"), "picture-v1")
	if err := os.Symlink("module.yaml", in("modules", "shop", "link")); err != nil {
		t.Fatal(err)
	}
	write(t, in("manifests", "flow.yaml"), "a file of its owner")

	m := &Manager{DataDir: data, Dir: in("backups"), Keep: 2, Driver: "sqlite", Version: "test",
		Snap: fakeSnap{db: data, ud: in("userdata")}, Log: slog.Default()}
	info, err := m.Create(context.Background(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	if info.Manifest.Database != "included" || info.Manifest.Workspaces[0] != "ws1" {
		t.Fatalf("manifest %+v", info.Manifest)
	}

	// Change everything, then restore.
	write(t, in("capiflow.db"), "db-v2")
	write(t, in("capiflow.db-wal"), "not of that database")
	write(t, in("userdata", "ws1.db"), "rows-v2")
	write(t, in("media", "ws1", "logo.png"), "picture-v2")
	write(t, in("media", "ws1", "later.png"), "later")
	write(t, in("modules", "shop", "module.yaml"), "id: changed")
	p, err := m.Path(info.Name)
	if err != nil {
		t.Fatal(err)
	}
	_, aside, err := Restore(p, data)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"capiflow.db": "db-v1", "userdata/ws1.db": "rows-v1", "acme/cert": "sealed",
		"modules/shop/module.yaml": "id: shop", "media/ws1/logo.png": "picture-v1", "manifests/flow.yaml": "a file of its owner"} {
		if got := read(t, in(name)); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if l, _ := os.Readlink(in("modules", "shop", "link")); l != "module.yaml" {
		t.Error("link not restored")
	}
	for _, name := range []string{"capiflow.db-wal", "media/ws1/later.png"} {
		if _, err := os.Stat(in(name)); err == nil {
			t.Errorf("%s, which the backup does not hold, is still there", name)
		}
	}
	for name, want := range map[string]string{"capiflow.db": "db-v2", "capiflow.db-wal": "not of that database", "userdata/ws1.db": "rows-v2", "media/ws1/later.png": "later"} {
		if got := read(t, filepath.Join(aside, name)); got != want {
			t.Errorf("kept aside, %s: %q, want %q", name, got, want)
		}
	}

	// Keep: only the newest two remain.
	for range 3 {
		if _, err := m.Create(context.Background(), "schedule"); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := m.List()
	if len(list) != 2 {
		t.Fatalf("kept %d backups, want 2", len(list))
	}
}

func TestNamesAndPaths(t *testing.T) {
	for _, n := range []string{"../x.tar.gz", "capiflow-1.tar.gz", "capiflow-20261214-030000.tar.gz/x"} {
		if ValidName(n) {
			t.Errorf("%q must be refused", n)
		}
	}
	if !ValidName("capiflow-20261214-030000.tar.gz") || !ValidName("capiflow-20261214-030000-2.tar.gz") {
		t.Fatal("valid names refused")
	}
	for _, n := range []string{"../../etc/passwd", "/etc/passwd", "media/../../x", ".."} {
		if _, err := destination(n); err == nil {
			t.Errorf("%q, which leaves the data folder, was accepted", n)
		}
	}
	for name, want := range map[string]string{"manifest.json": "", "secret.key": "", "volumes/site/a": "", "userdata/": "userdata",
		"capiflow.db": "capiflow.db", "capiflow.db/x": "", "media/ws1/a.png": "media/ws1/a.png", "./acme/cert": "acme/cert"} {
		if got, err := destination(name); got != want || err != nil {
			t.Errorf("%s goes to %q (%v), want %q", name, got, err, want)
		}
	}
}

// Settings changed while running take effect at once and are remembered;
// retention by age never deletes the newest backup.
func TestConfigureAndRetentionByAge(t *testing.T) {
	dir := t.TempDir()
	var saved Settings
	m := &Manager{Dir: dir, Keep: 7, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Persist: func(_ context.Context, s Settings) error { saved = s; return nil }}
	defer m.Stop()
	for _, line := range []string{"every day", "TZ=UTC"} {
		if err := m.Configure(context.Background(), Settings{Schedule: line, Keep: 3}); err == nil {
			t.Fatalf("%q, which is not cron, was accepted", line)
		}
		if err := m.Start(line); err == nil {
			t.Fatalf("a server started with the schedule %q", line)
		}
	}
	if err := m.Configure(context.Background(), Settings{Schedule: " 30 2 * * 0 ", Keep: 0, KeepDays: 10}); err != nil {
		t.Fatal(err)
	}
	if next := m.Next(); saved.Schedule != "30 2 * * 0" || saved.KeepDays != 10 || !next.After(time.Now()) || next.Weekday() != time.Sunday || next.Format("15:04") != "02:30" {
		t.Fatalf("saved %+v, next %v", saved, next)
	}
	// A paused server keeps the settings and makes none by itself.
	m.Paused = true
	if err := m.Configure(context.Background(), saved); err != nil || !m.Next().IsZero() || m.Settings().Schedule != "30 2 * * 0" {
		t.Fatalf("paused: %v, next %v, %+v", err, m.Next(), m.Settings())
	}
	m.Paused = false
	if err := m.Configure(context.Background(), Settings{KeepDays: 10}); err != nil || !m.Next().IsZero() {
		t.Fatalf("turning the schedule off: %v, next %v", err, m.Next())
	}
	now := time.Now()
	for _, days := range []int{40, 20, 15, 3} {
		at := now.AddDate(0, 0, -days)
		name := filepath.Join(dir, "capiflow-"+at.Format("20060102-150405")+".tar.gz")
		if err := os.WriteFile(name, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(name, at, at)
	}
	m.prune()
	list, _ := m.List()
	if len(list) != 1 {
		t.Fatalf("after pruning by age: %d backups, want the 3-day-old one", len(list))
	}
	os.Chtimes(filepath.Join(dir, list[0].Name), now.AddDate(0, 0, -90), now.AddDate(0, 0, -90))
	m.prune()
	if list, _ = m.List(); len(list) != 1 {
		t.Fatal("the only backup was deleted for being old")
	}
}

// A Postgres or MySQL database is not in the backup, and a restore leaves the
// one there is alone.
func TestDatabaseElsewhere(t *testing.T) {
	data := t.TempDir()
	write(t, filepath.Join(data, "userdata", "ws1.db"), "rows")
	m := &Manager{DataDir: data, Dir: filepath.Join(data, "backups"), Driver: "postgres", Version: "test",
		Snap: fakeSnap{db: data, ud: filepath.Join(data, "userdata")}, Log: slog.Default()}
	info, err := m.Create(context.Background(), "schedule")
	if err != nil || info.Manifest.Database != "external" || info.Manifest.Driver != "postgres" {
		t.Fatalf("%+v %v", info.Manifest, err)
	}
	write(t, filepath.Join(data, "capiflow.db"), "another")
	if _, _, err := Restore(filepath.Join(m.Dir, info.Name), data); err != nil || read(t, filepath.Join(data, "capiflow.db")) != "another" {
		t.Fatalf("restored: %v", err)
	}
}

// What cannot be copied fails the backup, which says why and leaves no file.
func TestBackupThatFails(t *testing.T) {
	data := t.TempDir()
	write(t, filepath.Join(data, "capiflow.db"), "db")
	m := &Manager{DataDir: data, Dir: filepath.Join(data, "backups"), Driver: "sqlite", Version: "test",
		Snap: fakeSnap{db: data, ud: filepath.Join(data, "userdata")}, Log: slog.New(slog.DiscardHandler)}
	ended := make(chan error, 1)
	if err := m.Begin("manual", func(_ Info, err error) { ended <- err }); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err == nil || !strings.Contains(err.Error(), "workspace ws1") {
		t.Fatalf("the tables of a workspace are not there: %v", err)
	}
	if st := m.Status(); st.Running || !strings.Contains(st.LastError, "workspace ws1") {
		t.Errorf("status %+v", st)
	}
	if left, _ := os.ReadDir(m.Dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
