package ctl

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/update"
)

// testWorkspace is the id of a workspace of the made-up servers.
const testWorkspace = "01a20000-0000-7000-8000-000000000001"

// newTestCommand is the last command of a path such as capiflow admin backup.
func newTestCommand(path ...string) *cobra.Command {
	var at *cobra.Command
	for _, name := range path {
		c := &cobra.Command{Use: name}
		if at != nil {
			at.AddCommand(c)
		}
		at = c
	}
	return at
}

// A server writes its own ctl.yaml with the login at the top level. The same
// form is read from the user's file, and the next change makes it a context.
func TestLoginAtTheTopLevel(t *testing.T) {
	file := scratch(t)
	os.WriteFile(file, []byte("server: https://old.example.com:8443\ntoken: lf_old\nworkspace: ws1\n"), 0o600)
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.Context != "old.example.com:8443" || s.Token != "lf_old" || s.Workspace != "ws1" {
		t.Fatalf("read: %+v", s)
	}
	// Read only: the file is untouched until the next change.
	if b, _ := os.ReadFile(file); !strings.HasPrefix(string(b), "server:") {
		t.Fatalf("rewritten on read: %s", b)
	}
	if _, err := Save(Settings{Server: "https://new.example.com", Token: "lf_new", Workspace: "ws2", Context: "new"}); err != nil {
		t.Fatal(err)
	}
	var f ctlFile
	b, _ := os.ReadFile(file)
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.Server != "" || f.Token != "" || f.Current != "new" || len(f.Contexts) != 2 {
		t.Fatalf("not a context: %s", b)
	}
	if c, ok := f.find("old.example.com:8443"); !ok || c.Token != "lf_old" || c.Workspace != "ws1" {
		t.Fatalf("the first login was lost: %s", b)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}

func TestUseLogoutAndContextFlag(t *testing.T) {
	scratch(t)
	Save(Settings{Server: "https://a.example.com", Token: "lf_a", Workspace: "w", Context: "a"})
	Save(Settings{Server: "https://b.example.com", Token: "lf_b", Workspace: "w", Context: "b"})
	if s, _ := Load(); s.Context != "b" {
		t.Fatalf("the last login is not current: %+v", s)
	}
	if _, _, err := run(t, "use", "a"); err != nil {
		t.Fatal(err)
	}
	if s, _ := Load(); s.Context != "a" || s.Token != "lf_a" {
		t.Fatalf("use: %+v", s)
	}
	if _, _, err := run(t, "use", "nope"); err == nil {
		t.Fatal("use of an unknown context")
	}
	// --context picks another for one command, without switching.
	contextFlag = "b"
	if s, _ := Load(); s.Context != "b" {
		t.Fatalf("--context: %+v", s)
	}
	contextFlag = "zzz"
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "no context named") {
		t.Fatalf("--context unknown: %v", err)
	}
	contextFlag = ""
	if s, _ := Load(); s.Context != "a" {
		t.Fatalf("--context switched: %+v", s)
	}
	// logout NAME forgets that one; logout alone, the current one.
	if out, _, err := run(t, "logout", "b"); err != nil || !strings.Contains(out, "Logged out of b") {
		t.Fatalf("logout b: %q %v", out, err)
	}
	if out, _, err := run(t, "logout"); err != nil || !strings.Contains(out, "Logged out of a") {
		t.Fatalf("logout: %q %v", out, err)
	}
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "capiflow login") {
		t.Fatalf("after logging out of everything: %v", err)
	}
	if _, err := os.Stat(os.Getenv("CAPIFLOW_CTL_CONFIG")); !os.IsNotExist(err) {
		t.Fatal("an empty ctl.yaml was left")
	}
}

func TestLocalContext(t *testing.T) {
	scratch(t)
	local := serverFiles()[0]
	os.MkdirAll(filepath.Dir(local), 0o700)
	os.WriteFile(local, []byte("server: http://127.0.0.1:7272\ntoken: lf_local\nworkspace: w\n"), 0o600)
	// A file of one's own does not take it by itself, and says it is there.
	if _, err := Load(); err == nil || err.Error() != "no current context: choose one with capiflow use NAME (known: local)" {
		t.Fatalf("with a file of one's own: %v", err)
	}
	// With CAPIFLOW_CTL_CONFIG unset, like root on the server with no
	// ~/.config file: the server's own file is used.
	os.Unsetenv("CAPIFLOW_CTL_CONFIG")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	s, err := Load()
	if err != nil || s.Context != LocalContext || s.Token != "lf_local" {
		t.Fatalf("local: %+v %v", s, err)
	}
	Save(Settings{Server: "https://a.example.com", Token: "lf_a", Workspace: "w", Context: "a"})
	if s, _ := Load(); s.Context != "a" {
		t.Fatalf("a login of one's own comes first: %+v", s)
	}
	contextFlag = LocalContext
	if s, _ := Load(); s.Context != LocalContext {
		t.Fatalf("--context local: %+v", s)
	}
	contextFlag = ""
	if _, _, err := run(t, "use", "local"); err != nil {
		t.Fatal(err)
	}
	if s, _ := Load(); s.Context != LocalContext {
		t.Fatalf("use local: %+v", s)
	}
	if _, _, err := run(t, "logout", "local"); err == nil {
		t.Fatal("logged out of local")
	}
}

// fakeServer answers like a capiflow server of version.
type fakeServer struct {
	*httptest.Server
	mu        sync.Mutex
	version   string
	installed string // what POST /update asked for
	posts     int
	// drain: an update waits for running work (until POST /restart/now, or
	// for drainPolls more health checks); draining while it does.
	drain      bool
	draining   bool
	drainPolls int
	pending    string
	refuseCut  bool // POST /restart/now answers 409
	slowCut    bool // POST /restart/now is accepted, but the server keeps draining
	noUntil    bool // /health names no time the wait ends
	paused     bool // nothing starts by itself on it
}

func newFakeServer(t *testing.T, version string) *fakeServer {
	f := &fakeServer{version: version}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer lf_ok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set(VersionHeader, f.version)
		send := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/auth/me":
			me := map[string]any{"user": map[string]any{"email": "ana@example.com", "isAdmin": true}}
			if f.paused {
				me["paused"] = true
			}
			send(me)
		case "GET /api/v1/update":
			send(map[string]any{"current": f.version, "available": true, "canApply": true,
				"latest": map[string]any{"version": "v1.3.0"}})
		case "GET /api/v1/update/releases":
			send(map[string]any{"current": f.version, "releases": []update.Release{{Version: "v1.3.0"}, {Version: "v1.2.0"}, {Version: "v1.1.0"}}})
		case "GET /api/v1/health":
			if !f.draining {
				send(map[string]any{"status": "ok", "version": f.version})
				return
			}
			if f.drainPolls--; f.drainPolls == 0 {
				f.draining, f.version = false, f.pending
			}
			h := map[string]any{"status": "draining", "running": 1, "until": time.Now().Add(time.Minute)}
			if f.noUntil {
				delete(h, "until")
			}
			send(h)
		case "POST /api/v1/restart/now":
			if !f.draining || f.refuseCut {
				w.WriteHeader(http.StatusConflict)
				send(map[string]any{"error": map[string]any{"code": "conflict", "message": "the server is not restarting"}})
				return
			}
			if !f.slowCut {
				f.draining, f.version = false, f.pending
			}
			w.WriteHeader(http.StatusAccepted)
			send(map[string]any{"executionsCut": 1, "answersCut": 2})
		case "POST /api/v1/update":
			var in struct{ Version string }
			json.NewDecoder(r.Body).Decode(&in)
			f.installed, f.version = in.Version, in.Version
			if f.drain {
				f.version, f.pending, f.draining = "v1.1.0", in.Version, true
			}
			f.posts++
			w.WriteHeader(http.StatusAccepted)
			send(map[string]any{"requested": in.Version, "backup": "b.tar.gz"})
		case "POST /api/v1/workspaces":
			f.posts++
			send(map[string]any{"id": "w2", "name": "x"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestTargetLineAndVersionWarning(t *testing.T) {
	scratch(t)
	srv := newFakeServer(t, "v1.2.0")
	Save(Settings{Server: srv.URL, Token: "lf_ok", Workspace: "w", Context: "prod"})
	old := Version
	Version = "v1.1.0"
	defer func() { Version = old }()

	_, errOut, err := run(t, "workspace", "create", "x")
	if err != nil {
		t.Fatal(err)
	}
	want := "→ prod (" + srv.URL + ")\n"
	if strings.Count(errOut, "→") != 1 || !strings.Contains(errOut, want) {
		t.Fatalf("target line: %q", errOut)
	}
	if strings.Count(errOut, "Warning: your capiflow is v1.1.0 and the server is v1.2.0. Run: capiflow local update") != 1 {
		t.Fatalf("version warning: %q", errOut)
	}
	// -o json or yaml: nothing but the data.
	for _, o := range []string{"json", "yaml"} {
		cmd := &cobra.Command{Use: "x", Run: func(*cobra.Command, []string) {}}
		var output string
		outputFlag(cmd, &output)
		cmd.SetArgs([]string{"-o", o})
		cmd.Execute()
		Begin(cmd)
		_, said := captured(t, func() {
			c, err := connect()
			if err == nil {
				err = c.Do(t.Context(), "POST", "/workspaces", map[string]any{"name": "x"}, nil)
			}
			if err != nil {
				t.Error(err)
			}
		})
		if said != "" {
			t.Fatalf("-o %s printed %q on stderr", o, said)
		}
	}
	// Reading prints no target; the same version, no warning.
	Version = "v1.2.0"
	if _, errOut, _ := run(t, "status"); errOut != "" {
		t.Fatalf("status: %q", errOut)
	}
}

// capiflow use alone lists the servers, each with its version, the release that
// is out and whether it answers.
func TestUseListsTheServers(t *testing.T) {
	scratch(t)
	srv := newFakeServer(t, "v1.2.0")
	Save(Settings{Server: "http://127.0.0.1:1", Token: "lf_ok", Workspace: "w", Context: "gone"})
	Save(Settings{Server: srv.URL, Token: "lf_ok", Workspace: "w", Context: "prod"})
	old := Version
	Version = "v1.1.0"
	defer func() { Version = old }()
	out, errOut, err := run(t, "use")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"* ", "prod", "ana@example.com", "v1.2.0", "v1.3.0 available", "gone", "unreachable",
		"This capiflow is v1.1.0, older than the server's v1.2.0. Run: capiflow local update"} {
		if !strings.Contains(out, want) {
			t.Errorf("capiflow use lacks %q:\n%s", want, out)
		}
	}
	if errOut != "" {
		t.Errorf("capiflow use says twice that this command is older: %q", errOut)
	}
	out, _, err = run(t, "use", "-o", "json")
	var got struct {
		Contexts []contextStatus
	}
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got.Contexts) != 2 || strings.Contains(out, "paused") {
		t.Fatalf("json: %v %s", err, out)
	}
	srv.mu.Lock()
	srv.paused = true
	srv.mu.Unlock()
	if out, _, err = run(t, "use"); err != nil || !strings.Contains(out, "v1.2.0 (paused)") {
		t.Errorf("a paused server is not said to be one: %v\n%s", err, out)
	}
	if _, _, err = run(t, "use", "prod", "-o", "json"); err == nil || !strings.Contains(err.Error(), "-o goes with capiflow use alone") {
		t.Errorf("-o with a name: %v", err)
	}
}

func TestUpdateListAndVersion(t *testing.T) {
	scratch(t)
	srv := newFakeServer(t, "v1.1.0")
	Save(Settings{Server: srv.URL, Token: "lf_ok", Workspace: "w", Context: "prod"})
	old := Version
	Version = "v1.1.0"
	defer func() { Version = old }()

	out, _, err := run(t, "admin", "update", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !regexpLine(out, "v1.3.0", "newer") || !regexpLine(out, "v1.1.0", "installed") {
		t.Fatalf("update list:\n%s", out)
	}
	// No terminal and no --yes: refused, nothing asked of the server.
	oldTerm := terminal
	defer func() { terminal = oldTerm }()
	terminal = func() (io.Reader, bool) { return strings.NewReader(""), false }
	if _, _, err := run(t, "admin", "update", "v1.2.0"); err == nil || !strings.Contains(err.Error(), "--yes") || srv.posts != 0 {
		t.Fatalf("without a terminal: %v (posts %d)", err, srv.posts)
	}
	// Not a release: refused.
	if _, _, err := run(t, "admin", "update", "v1.2.5", "--yes"); err == nil || srv.posts != 0 {
		t.Fatalf("unknown release: %v", err)
	}
	// Answered no on the terminal.
	terminal = func() (io.Reader, bool) { return strings.NewReader("n\n"), true }
	if _, _, err := run(t, "admin", "update", "v1.2.0"); err == nil || srv.posts != 0 {
		t.Fatalf("answered no: %v", err)
	}
	// Answered yes: the question names the target and the versions.
	terminal = func() (io.Reader, bool) { return strings.NewReader("y\n"), true }
	out, errOut, err := run(t, "admin", "update", "v1.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if srv.installed != "v1.2.0" || !strings.Contains(out, "The server runs v1.2.0") {
		t.Fatalf("update: installed %q, out %q", srv.installed, out)
	}
	if !strings.Contains(errOut, "→ prod ("+srv.URL+")\nServer: v1.1.0 → v1.2.0. Back up, install and restart? [y/N]") {
		t.Fatalf("question: %q", errOut)
	}
	// Going back is refused.
	if _, _, err := run(t, "admin", "update", "v1.1.0", "--yes"); err == nil {
		t.Fatal("an older release was asked for")
	}
}

func regexpLine(out, a, b string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, a) && strings.Contains(l, b) {
			return true
		}
	}
	return false
}

// A restart waits for running work: capiflow admin update says so and waits; --now
// stops the wait, also on a server that is already restarting.
func TestUpdateNow(t *testing.T) {
	scratch(t)
	quickly(t)
	srv := newFakeServer(t, "v1.1.0")
	Save(Settings{Server: srv.URL, Token: "lf_ok", Workspace: "w", Context: "prod"})
	old := Version
	Version = "v1.3.0"
	defer func() { Version = old }()

	srv.drain, srv.drainPolls = true, -1
	out, _, err := run(t, "admin", "update", "v1.2.0", "--yes", "--now")
	if err != nil || !strings.Contains(out, "Restarting now: cut 1 execution and 2 answers of the assistant.\n") || !strings.Contains(out, "The server runs v1.2.0") {
		t.Fatalf("update --now: %v\n%s", err, out)
	}

	// Without --now it says what the restart waits for, and waits.
	srv.drainPolls = 2
	out, _, err = run(t, "admin", "update", "v1.3.0", "--yes")
	if err != nil || !strings.Contains(out, "Note: the server is restarting; it lets 1 execution finish first (until ") ||
		!strings.Contains(out, "The server runs v1.3.0") {
		t.Fatalf("update waiting: %v\n%s", err, out)
	}

	// Already restarting (asked in the panel): without --now, what it waits
	// for; with --now, the wait stops and the server answers again.
	srv.mu.Lock()
	srv.draining, srv.pending, srv.drainPolls = true, "v1.3.0", -1
	srv.mu.Unlock()
	if _, _, err := run(t, "admin", "update"); err == nil || !strings.Contains(err.Error(), "capiflow admin update --now stops waiting") {
		t.Fatalf("restarting, no --now: %v", err)
	}
	out, _, err = run(t, "admin", "update", "--now")
	if err != nil || !strings.Contains(out, "Restarting now") || !strings.Contains(out, "The server runs v1.3.0") {
		t.Fatalf("restarting, --now: %v\n%s", err, out)
	}

	// The server refuses to cut, or does not come back in time.
	srv.mu.Lock()
	srv.draining, srv.refuseCut = true, true
	srv.mu.Unlock()
	if _, _, err := run(t, "admin", "update", "--now"); err == nil || !strings.Contains(err.Error(), "not restarting") {
		t.Fatalf("refused: %v", err)
	}
	srv.mu.Lock()
	srv.version, srv.drain, srv.draining, srv.refuseCut = "v1.1.0", true, false, true
	srv.mu.Unlock()
	if _, _, err := run(t, "admin", "update", "v1.2.0", "--yes", "--now"); err == nil {
		t.Fatal("update --now went on after the cut was refused")
	}
	// An update whose restart never ends.
	srv.mu.Lock()
	srv.version, srv.draining, srv.refuseCut, srv.noUntil, srv.drainPolls = "v1.1.0", false, false, true, -1
	srv.mu.Unlock()
	if _, _, err := run(t, "admin", "update", "v1.2.0", "--yes", "--timeout", "1s"); err == nil || !strings.Contains(err.Error(), "did not answer in time") {
		t.Fatalf("restart never ends: %v", err)
	}
	srv.mu.Lock()
	srv.slowCut = true
	srv.mu.Unlock()
	if _, _, err := run(t, "admin", "update", "--now", "--timeout", "1s"); err == nil || !strings.Contains(err.Error(), "did not answer in 1s") {
		t.Fatalf("never back: %v", err)
	}
	if h := (serverHealth{Running: 2, Answering: 1}).waiting(); h != "the server is restarting; it lets 2 executions and 1 answer of the assistant finish first" {
		t.Errorf("waiting: %q", h)
	}
	if h := (serverHealth{Status: "draining"}).waiting(); h != "the server is restarting" {
		t.Errorf("waiting with nothing named: %q", h)
	}
}
