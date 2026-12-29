package ctl

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	aBackup    = `{"name":"capiflow-20261201-030000.tar.gz","size":1572864,"created":"2026-12-01T12:00:00Z","manifest":{"trigger":"schedule"}}`
	someBackup = `{"backups":[` + aBackup + `,{"name":"copied.tar.gz","size":12,"created":"2026-12-01T12:00:00Z"}],"dir":"/opt/capiflow/data/backups","schedule":"0 3 * * *","next":"2026-12-02T12:00:00Z","keep":7,"keepDays":30,"database":"external","disks":[{"path":"/opt/capiflow","used":1073741824,"free":3221225472}]}`
)

func TestBackups(t *testing.T) {
	quickly(t)
	srv := play(t, map[string]string{"GET /backups": someBackup, "POST /backups": `{}`, "DELETE /backups/copied.tar.gz": `{}`, "GET /backups/copied.tar.gz": "what it holds"})
	out, _, err := run(t, "admin", "backup")
	for _, want := range []string{"NAME SIZE MADE BY capiflow-20261201-030000.tar.gz 1.5 MB 2026-12-01", " schedule copied.tar.gz 12 B 2026-12-01", "Kept in /opt/capiflow/data/backups; schedule 0 3 * * * (next 2026-12-02",
		"; the newest 7 are kept, none for more than 30 days.", "Disk of /opt/capiflow: 3 GB free of 4 GB.", "The database is Postgres or MySQL: back it up with its own tools"} {
		if err != nil || !strings.Contains(flat(out), want) {
			t.Errorf("%v\n%s\nlacks %s", err, out, want)
		}
	}
	if out, _, err := run(t, "admin", "backup", "create", "--no-wait"); err != nil || out != "Backup started.\n" {
		t.Errorf("started: %v %q", err, out)
	}
	srv.answers["GET /backups"] = []string{`{"running":true}`, `{"running":true}`, someBackup}
	if out, errOut, err := run(t, "admin", "backup", "create"); err != nil || out != "Made capiflow-20261201-030000.tar.gz (1.5 MB)\n" || !strings.HasSuffix(errOut, "Making the backup..\n") {
		t.Errorf("made: %v %q %q", err, out, errOut)
	}
	srv.answers["GET /backups"] = []string{`{"lastError":"the disk is full"}`}
	if _, _, err := run(t, "admin", "backup", "create"); err == nil || err.Error() != "the backup failed: the disk is full" {
		t.Errorf("failed: %v", err)
	}
	if out, _, err := run(t, "admin", "backup", "delete", "copied.tar.gz"); err != nil || out != "Deleted copied.tar.gz\n" {
		t.Errorf("deleted: %v %q", err, out)
	}

	dir := t.TempDir()
	for to, file := range map[string]string{dir: filepath.Join(dir, "copied.tar.gz"), filepath.Join(dir, "mine"): filepath.Join(dir, "mine")} {
		if _, errOut, err := run(t, "admin", "backup", "download", "copied.tar.gz", "-o", to); err != nil || errOut != "Wrote "+file+" (13 B)\n" {
			t.Errorf("downloaded: %v %q", err, errOut)
		}
		if b, err := os.ReadFile(file); err != nil || string(b) != "what it holds" {
			t.Errorf("%s holds %q, %v", file, b, err)
		}
		if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("others may read %s: %v %v", file, st.Mode(), err)
		}
	}
	if _, _, err := run(t, "admin", "backup", "download", "copied.tar.gz", "-o", filepath.Join(dir, "no", "folder")); err == nil {
		t.Error("written where there is no folder")
	}
}

// Changing one of the settings keeps the others.
func TestBackupSettings(t *testing.T) {
	srv := play(t, map[string]string{"GET /backups": someBackup, "PUT /backups/settings": `{"schedule":"","keep":0,"keepDays":60}`})
	if out, _, err := run(t, "admin", "backup", "settings"); err != nil || !strings.HasPrefix(out, "Schedule: 0 3 * * * (next 2026-12-02") || !strings.HasSuffix(out, "Retention: the newest 7 are kept, none for more than 30 days\n") {
		t.Errorf("shown: %v %q", err, out)
	}
	for args, want := range map[string]map[string]any{
		"--off":                  {"schedule": "", "keep": 7.0, "keepDays": 30.0},
		"--keep-days 60":         {"schedule": "0 3 * * *", "keep": 7.0, "keepDays": 60.0},
		"--schedule @daily":      {"schedule": "@daily", "keep": 7.0, "keepDays": 30.0},
		"--keep 0 --keep-days 0": {"schedule": "0 3 * * *", "keep": 0.0, "keepDays": 0.0},
	} {
		out, _, err := run(t, append([]string{"admin", "backup", "settings"}, strings.Fields(args)...)...)
		if got := srv.sent(t, "PUT /backups/settings"); err != nil || out != "Schedule: off\nRetention: kept for 60 days\n" || !reflect.DeepEqual(got, want) {
			t.Errorf("settings %s: %v %q, sent %v", args, err, out, got)
		}
	}
	for want, n := range map[string][2]int{"all are kept (no limit)": {0, 0}, "the newest 3 are kept": {3, 0}} {
		if got := retentionText(n[0], n[1]); got != want {
			t.Errorf("%v: %q, want %q", n, got, want)
		}
	}
}
