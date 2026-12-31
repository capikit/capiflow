package scheduler

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Everything that runs on a schedule does it by the clock on the wall.
func TestSchedulesUseWallcron(t *testing.T) {
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if text := string(b); strings.Contains(strings.ReplaceAll(text, "wallcron.New(", ""), "cron.New(") {
			t.Errorf("%s: use wallcron.New, or its schedules wait for a machine that slept", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
