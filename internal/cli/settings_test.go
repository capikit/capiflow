package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/config"
)

// The commands on the settings write a file to fill in, never over one that
// is there, and show what is in effect without its secrets.
func TestSettingsCommands(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CAPIFLOW_CONFIG", "")
	t.Chdir(t.TempDir())
	if out := runCLI(t, "local", "config", "example"); out != string(config.Example()) {
		t.Errorf("config example: %.80q", out)
	}

	t.Setenv("CAPIFLOW_PORT", "8000")
	t.Setenv("CAPIFLOW_DB_DSN", "postgres://capiflow:made-up@192.0.2.10/capiflow")
	file := filepath.Join("settings", "capiflow.yaml")
	if err := capiflow(ctx, "local", "config", "init", "-o", file); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(file)
	if err != nil || !bytes.Contains(written, []byte("\nport: \"8000\"")) || bytes.Contains(written, []byte("made-up")) {
		t.Errorf("config init: %v\n%s", err, written)
	}
	t.Setenv("CAPIFLOW_PORT", "8001")
	if err := capiflow(ctx, "local", "config", "init", "-o", file); err == nil || !strings.Contains(err.Error(), file+" already exists; use --force") {
		t.Errorf("config init over a file: %v", err)
	}
	if err := capiflow(ctx, "local", "config", "init", "-o", file, "--force"); err != nil {
		t.Error(err)
	}
	if again, _ := os.ReadFile(file); !bytes.Contains(again, []byte("\nport: \"8001\"")) {
		t.Error("config init --force did not write the file again")
	}

	t.Setenv("CAPIFLOW_PORT", "")
	out := runCLI(t, "local", "config", "show", "--config", file)
	if !strings.Contains(out, "port: \"8001\"\n") || strings.Contains(out, "made-up") {
		t.Errorf("config show: %s", out)
	}
	var shown map[string]any
	if err := json.Unmarshal([]byte(runCLI(t, "local", "config", "show", "-o", "json", "--config", file)), &shown); err != nil || shown["port"] != "8001" {
		t.Errorf("config show -o json: %v %v", err, shown["port"])
	}
	if err := capiflow(ctx, "local", "config", "show", "-o", "table", "--config", file); err == nil || !strings.Contains(err.Error(), "use yaml, json or env") {
		t.Errorf("config show -o table: %v", err)
	}

	// A server does not start on a file that is wrong.
	if err := os.WriteFile(file, []byte("port: \"8001\"\nport: \"8002\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := capiflow(ctx, "local", "run", "--config", file); err == nil || !strings.Contains(err.Error(), "capiflow local config validate "+file) {
		t.Errorf("run with a wrong file: %v", err)
	}
}
