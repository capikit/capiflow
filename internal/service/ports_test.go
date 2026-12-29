package service

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// installed is a server as capiflow local install leaves it, in a folder: the
// binary (a script that shows the settings in the file "settings"), its
// files, the socket unit holding was, and a systemctl that notes what it is
// asked and says the service is in state.
func installed(t *testing.T, was []string, settings, state string) (l Layout, asked func() string) {
	t.Helper()
	dir := t.TempDir()
	l = Layout{Prefix: dir, User: "capiflow", Units: dir}
	log := filepath.Join(dir, "asked")
	for file, text := range map[string]string{
		l.Bin():                         "#!/bin/sh\ncat " + dir + "/settings 2>/dev/null || { echo 'Error: made-up reason' >&2; exit 1; }\n",
		l.Config():                      "port: \"8000\"\n",
		filepath.Join(dir, "settings"):  settings,
		filepath.Join(dir, "systemctl"): "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$*\" in *ActiveState*) echo " + state + " ;; esac\n",
		l.Socket():                      string(l.SocketFile(was)),
	} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	oldRun, oldRoot, oldHealthy := systemdRun, isRoot, healthy
	t.Cleanup(func() { systemdRun, isRoot, healthy = oldRun, oldRoot, oldHealthy })
	systemdRun, isRoot = func() bool { return true }, func() bool { return true }
	healthy = func(context.Context, string, time.Duration) bool { return true }
	return l, func() string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		var out []string
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if !strings.HasPrefix(line, "show ") {
				out = append(out, line)
			}
		}
		return strings.Join(out, "; ")
	}
}

const (
	settings8000 = "CAPIFLOW_ADDRESS=0.0.0.0\nCAPIFLOW_PORT=8000\nCAPIFLOW_ACME_ENABLED=true\n"
	moves        = "daemon-reload; stop capiflow.service capiflow.socket; start capiflow.socket; start capiflow.service"
)

// An address, a port or automatic HTTPS changed in the settings is applied by
// a restart: the unit that holds the ports is written again and they change
// hands.
func TestRestartAppliesTheAddresses(t *testing.T) {
	l, asked := installed(t, []string{"127.0.0.1:7272"}, settings8000, "active")
	var out bytes.Buffer
	if err := l.Restart(context.Background(), false, time.Second, &out); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != moves {
		t.Errorf("asked systemd: %s", got)
	}
	if b, _ := os.ReadFile(l.Socket()); strings.Join(held(b), " ") != "0.0.0.0:8000 :80 :443" {
		t.Errorf("the unit holds %v", held(b))
	}
	const answers = "capiflow answers at http://127.0.0.1:8000\n"
	if got := out.String(); !strings.Contains(got, "from 127.0.0.1:7272 to 0.0.0.0:8000, :80, :443") || !strings.HasSuffix(got, answers) {
		t.Errorf("it says %q", got)
	}
	// Once applied, a restart is a restart.
	out.Reset()
	if err := l.Restart(context.Background(), false, time.Second, &out); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != "restart capiflow.service" || out.String() != answers {
		t.Errorf("asked systemd: %s; it says %q", got, out.String())
	}
}

// A start or a restart that brings nothing back is an error, with the ports
// where they were or on others. One that systemd starts again and again is
// noticed before the wait ends.
func TestStartThatDoesNotAnswer(t *testing.T) {
	never := func(context.Context, string, time.Duration) bool { return false }
	for _, was := range []string{"127.0.0.1:7272", "0.0.0.0:8000 :80 :443"} {
		l, _ := installed(t, strings.Fields(was), settings8000, "inactive")
		healthy = never
		for what, do := range map[string]func() error{
			"restart": func() error { return l.Restart(context.Background(), false, time.Millisecond, new(bytes.Buffer)) },
			"start":   func() error { return l.Start(context.Background(), time.Millisecond, new(bytes.Buffer)) },
		} {
			if err := do(); err == nil || !strings.Contains(err.Error(), "did not answer at http://127.0.0.1:8000") {
				t.Errorf("%s from %s: %v", what, was, err)
			}
		}
	}
	oldCtl, oldPoll := systemctlOut, pollEvery
	t.Cleanup(func() { systemctlOut, pollEvery = oldCtl, oldPoll })
	starts := 0
	systemctlOut = func(context.Context, ...string) (string, error) { starts++; return strconv.Itoa(starts), nil }
	if err := answers(context.Background(), "http://127.0.0.1:8000", time.Hour, new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "stops right after it starts") {
		t.Errorf("started again and again: %v", err)
	}
	// The person who waits gives up.
	systemctlOut = func(context.Context, ...string) (string, error) { return "0", nil }
	ctx, stop := context.WithCancel(context.Background())
	stop()
	if err := answers(ctx, "http://127.0.0.1:8000", time.Hour, new(bytes.Buffer)); !errors.Is(err, context.Canceled) {
		t.Errorf("given up: %v", err)
	}
}

// Stopped, or kept from starting at boot, capiflow lets go of its ports too:
// the next connection would start it.
func TestSystemctlUnits(t *testing.T) {
	_, asked := installed(t, nil, settings8000, "active")
	for verb, want := range map[string]string{
		"stop":    "stop capiflow.service capiflow.socket",
		"disable": "disable capiflow.service capiflow.socket",
		"enable":  "enable capiflow.service capiflow.socket",
		"restart": "restart capiflow.service",
	} {
		if err := Systemctl(context.Background(), verb); err != nil {
			t.Fatal(err)
		}
		if got := asked(); got != want {
			t.Errorf("asked systemd: %s, want %s", got, want)
		}
	}
	systemdRun = func() bool { return false }
	if err := Systemctl(context.Background(), "stop"); !errors.Is(err, ErrNoSystemd) {
		t.Errorf("without systemd: %v", err)
	}
}

func TestStartAppliesTheAddresses(t *testing.T) {
	l, asked := installed(t, []string{"127.0.0.1:7272"}, settings8000, "inactive")
	if err := l.Start(context.Background(), time.Second, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != moves {
		t.Errorf("asked systemd: %s", got)
	}
	// One that runs is not stopped by a start.
	l, asked = installed(t, []string{"127.0.0.1:7272"}, settings8000, "active")
	if err := l.Start(context.Background(), time.Second, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != "start capiflow.service" {
		t.Errorf("asked systemd: %s", got)
	}
}

// With settings the server does not start with, the one that runs goes on.
func TestRestartRefusesWrongSettings(t *testing.T) {
	try := func(l Layout, asked func() string, want string) {
		t.Helper()
		for what, do := range map[string]func() error{
			"restart":       func() error { return l.Restart(context.Background(), false, time.Second, new(bytes.Buffer)) },
			"restart --now": func() error { return l.Restart(context.Background(), true, time.Second, new(bytes.Buffer)) },
			"start":         func() error { return l.Start(context.Background(), time.Second, new(bytes.Buffer)) },
		} {
			if err := do(); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want %q", what, err, want)
			}
			if got := asked(); got != "" {
				t.Errorf("%s asked systemd: %s", what, got)
			}
		}
		if b, _ := os.ReadFile(l.Socket()); strings.Join(held(b), " ") != "127.0.0.1:7272" {
			t.Errorf("the ports changed: %v", held(b))
		}
	}
	l, asked := installed(t, []string{"127.0.0.1:7272"}, settings8000, "inactive")
	if err := os.WriteFile(l.Config(), []byte("port: \"8000\"\nport: \"9000\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	try(l, asked, "line 2: port: already on line 1")

	l, asked = installed(t, []string{"127.0.0.1:7272"}, settings8000, "inactive")
	if err := os.Remove(filepath.Join(l.Prefix, "settings")); err != nil {
		t.Fatal(err)
	}
	try(l, asked, "made-up reason")

	l, asked = installed(t, []string{"127.0.0.1:7272"}, settings8000, "inactive")
	if err := os.Remove(l.Config()); err != nil {
		t.Fatal(err)
	}
	try(l, asked, "no such file")
}

// Someone who is not root, and a server without the socket unit, get the
// restart systemd makes.
func TestRestartLeavesThePorts(t *testing.T) {
	l, asked := installed(t, []string{"127.0.0.1:7272"}, settings8000, "active")
	isRoot = func() bool { return false }
	if err := l.Restart(context.Background(), false, time.Second, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != "restart capiflow.service" {
		t.Errorf("asked systemd: %s", got)
	}
	isRoot = func() bool { return true }
	if err := os.Remove(l.Socket()); err != nil {
		t.Fatal(err)
	}
	if err := l.Restart(context.Background(), false, time.Second, new(bytes.Buffer)); err != nil {
		t.Fatal(err)
	}
	if got := asked(); got != "restart capiflow.service" {
		t.Errorf("asked systemd: %s", got)
	}
}

// A restart that does not wait, with other ports: the running server is
// asked at the address it still has, and is stopped with its ports.
func TestRestartNowMoves(t *testing.T) {
	m := &fakeMachine{pid: "100", state: "active", status: "ok"}
	srv := m.install(t)
	var out bytes.Buffer
	if err := restartNow(context.Background(), srv.URL, srv.URL, true, 5*time.Second, &out); err != nil {
		t.Fatal(err)
	}
	var calls []string
	for _, c := range m.calls {
		if !strings.HasPrefix(c, "show ") {
			calls = append(calls, c)
		}
	}
	want := "stop --no-block capiflow.service capiflow.socket; " + strings.TrimPrefix(moves, "daemon-reload; ")
	if got := strings.Join(calls, "; "); got != want {
		t.Errorf("asked systemd: %s", got)
	}
	if len(m.stopped) != 1 {
		t.Errorf("stopped %v, want the old process once", m.stopped)
	}
}

// Who cannot read the settings still learns where capiflow answers.
func TestEndpointWithoutTheSettings(t *testing.T) {
	l, _ := installed(t, []string{":8000", ":443"}, "CAPIFLOW_ADDRESS=::1\nCAPIFLOW_PORT=9000\nCAPIFLOW_TLS_CERT_FILE=/etc/ssl/x.pem\n", "active")
	if got := l.Endpoint(context.Background()); got != "https://[::1]:9000" {
		t.Errorf("with the settings: %s", got)
	}
	if err := os.Remove(filepath.Join(l.Prefix, "settings")); err != nil {
		t.Fatal(err)
	}
	if got := l.Endpoint(context.Background()); got != "http://127.0.0.1:8000" {
		t.Errorf("without: %s", got)
	}
	if err := os.Remove(l.Socket()); err != nil {
		t.Fatal(err)
	}
	if got := l.Endpoint(context.Background()); got != "http://127.0.0.1:7272" {
		t.Errorf("with neither: %s", got)
	}
}

// Settings that cannot be read leave the ports of an earlier install alone.
func TestInstallKeepsThePortsItCannotRead(t *testing.T) {
	l, _ := installed(t, []string{"127.0.0.1:7272"}, settings8000, "active")
	var out bytes.Buffer
	in := &Installer{Layout: l, Options: Options{Out: &out}}
	if err := os.Remove(filepath.Join(l.Prefix, "settings")); err != nil {
		t.Fatal(err)
	}
	if err := in.units(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(l.Socket()); in.socketChanged || strings.Join(held(b), " ") != "127.0.0.1:7272" || !strings.Contains(out.String(), "stay as they were") {
		t.Errorf("changed %v, holds %v, says %q", in.socketChanged, held(b), out.String())
	}
	if err := os.WriteFile(filepath.Join(l.Prefix, "settings"), []byte(settings8000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := in.units(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(l.Socket()); !in.socketChanged || held(b)[0] != "0.0.0.0:8000" {
		t.Errorf("changed %v, holds %v", in.socketChanged, held(b))
	}
}
