package config

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDefaultDataDir(t *testing.T) {
	home := func() (string, error) { return "/home/user", nil }
	if d := defaultDataDir(0, home); d != "/opt/capiflow/data" {
		t.Fatalf("root: %s", d)
	}
	if d := defaultDataDir(1000, home); d != filepath.Join("/home/user", ".capiflow", "data") {
		t.Fatalf("user: %s", d)
	}
	noHome := func() (string, error) { return "", errors.New("no home") }
	if d := defaultDataDir(1000, noHome); d != "data" {
		t.Fatalf("no home: %s", d)
	}
}

// The folders inside the data folder follow it, set or not.
func TestFoldersOfTheDataDir(t *testing.T) {
	in := func(c *Config) bool {
		return c.ManifestsDir == filepath.Join(c.DataDir, "manifests") && c.BackupDir == filepath.Join(c.DataDir, "backups")
	}
	if c := Load(New()); !filepath.IsAbs(c.DataDir) || !in(c) {
		t.Errorf("default: data %s, manifests %s, backups %s", c.DataDir, c.ManifestsDir, c.BackupDir)
	}
	t.Setenv("CAPIFLOW_DATA_DIR", "/srv/flows")
	if c := Load(New()); c.DataDir != "/srv/flows" || !in(c) {
		t.Errorf("set: data %s, manifests %s, backups %s", c.DataDir, c.ManifestsDir, c.BackupDir)
	}
}

// A folder written from where the server starts, like ./data, is kept whole:
// the containers start from another place and would not find it.
func TestRelativeFoldersAreMadeWhole(t *testing.T) {
	t.Setenv("CAPIFLOW_DATA_DIR", "./data")
	t.Setenv("CAPIFLOW_BACKUP_DIR", "copies")
	t.Setenv("CAPIFLOW_MANIFESTS_DIR", "../files")
	here := t.TempDir()
	t.Chdir(here)
	c := Load(New())
	for name, got := range map[string][2]string{
		"data":      {c.DataDir, filepath.Join(here, "data")},
		"backups":   {c.BackupDir, filepath.Join(here, "copies")},
		"manifests": {c.ManifestsDir, filepath.Join(filepath.Dir(here), "files")},
	} {
		if got[0] != got[1] {
			t.Errorf("%s: %s, want %s", name, got[0], got[1])
		}
	}
	t.Setenv("CAPIFLOW_MANIFESTS_DIR", "off")
	if c := Load(New()); c.ManifestsDir != "" {
		t.Errorf("manifests turned off: %s", c.ManifestsDir)
	}
}
