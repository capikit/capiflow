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
