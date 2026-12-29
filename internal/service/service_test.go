package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnitFile(t *testing.T) {
	u := string(Default.UnitFile(true, false))
	for _, want := range []string{"ExecStart=/opt/capiflow/bin/capiflow local run --config /opt/capiflow/config.yaml",
		"LoadCredentialEncrypted=master_key:" + KeyEncrypted, "# AmbientCapabilities", "ReadWritePaths=/opt/capiflow/data /opt/capiflow/home",
		"\nKillMode=mixed\n", "\nNoNewPrivileges=yes\n"} {
		if !strings.Contains(u, want) {
			t.Errorf("unit lacks %q", want)
		}
	}
	if HasPublicPorts([]byte(u)) {
		t.Error("public ports granted without asking")
	}
	p := Default.UnitFile(false, true)
	if !HasPublicPorts(p) || !strings.Contains(string(p), "LoadCredential=master_key:"+KeyPlain) {
		t.Error("plain key or public ports missing")
	}
	if up := string(Default.UpdateUnitFile()); !strings.Contains(up, "--request /opt/capiflow/data/update/request") ||
		!strings.Contains(up, "Description=Install the capiflow update approved in the panel\n") {
		t.Errorf("update unit:\n%s", up)
	}
}

func TestWriteIfChanged(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x")
	if w, err := WriteIfChanged(f, []byte("a"), 0o644); !w || err != nil {
		t.Fatal(w, err)
	}
	if w, _ := WriteIfChanged(f, []byte("a"), 0o644); w {
		t.Fatal("rewrote the same content")
	}
	if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o644 {
		t.Fatal(fi.Mode())
	}
}

func TestSocketFile(t *testing.T) {
	s := string(Default.SocketFile([]string{"127.0.0.1:7272", ":80", "[::1]:443", "bad"}))
	for _, want := range []string{"ListenStream=127.0.0.1:7272\n", "ListenStream=80\n", "ListenStream=[::1]:443\n", "WantedBy=sockets.target"} {
		if !strings.Contains(s, want) {
			t.Errorf("socket unit lacks %q:\n%s", want, s)
		}
	}
	if strings.Count(s, "ListenStream=") != 3 {
		t.Errorf("an address that is not one was kept:\n%s", s)
	}
	if !strings.Contains(string(Default.UnitFile(true, false)), "Wants=network-online.target capiflow.socket") {
		t.Error("the service does not ask for its socket unit")
	}
}
