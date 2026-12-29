package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// scratch gives a test its own ctl.yaml and no server on this machine.
func scratch(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "ctl.yaml")
	t.Setenv("CAPIFLOW_CTL_CONFIG", file)
	t.Setenv("HOME", dir)
	for _, k := range []string{"CAPIFLOW_SERVER", "CAPIFLOW_TOKEN", "CAPIFLOW_WORKSPACE", "CAPIFLOW_DATA_DIR"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	old := serverFiles
	serverFiles = func() []string { return []string{filepath.Join(dir, "server", "ctl.yaml")} }
	t.Cleanup(func() { serverFiles = old; contextFlag, workspaceFlag, connected = "", "", nil })
	return file
}

// run executes capiflow ARGS and returns standard output and standard error.
func run(t *testing.T, args ...string) (out, errOut string, err error) {
	t.Helper()
	root := &cobra.Command{Use: "capiflow", SilenceErrors: true, SilenceUsage: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) { Begin(cmd) }}
	GlobalFlags(root)
	root.AddGroup(HelpGroups()...)
	root.AddCommand(Commands(nil)...)
	root.SetArgs(args)
	out, errOut = captured(t, func() { err = root.Execute() })
	return out, errOut, err
}

// captured is what do writes to standard output and standard error.
func captured(t *testing.T, do func()) (out, errOut string) {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var errBuf bytes.Buffer
	oldOut, oldErr := os.Stdout, stderr
	os.Stdout, stderr = wr, &errBuf
	defer func() { os.Stdout, stderr = oldOut, oldErr }()
	done := make(chan string)
	go func() { b, _ := io.ReadAll(rd); done <- string(b) }()
	do()
	wr.Close()
	return <-done, errBuf.String()
}

// printed is what do writes to standard output.
func printed(t *testing.T, do func()) string {
	t.Helper()
	out, _ := captured(t, do)
	return out
}

// quickly makes the commands that wait look again at once.
func quickly(t *testing.T) {
	t.Helper()
	old := waitEvery
	waitEvery = time.Millisecond
	t.Cleanup(func() { waitEvery = old })
}

// played is a server that gives each request the answer written for it, and
// keeps what it was asked. A request is written METHOD PATH, where "ws" stands
// for the workspace: "GET ws/workflows", "GET /backups".
type played struct {
	version string // what it says it is; "" says nothing
	mu      sync.Mutex
	answers map[string][]string
	asked   []asked
}

type asked struct{ what, body string }

// play starts one and signs in to it by the environment. An answer is JSON,
// after its status when that is not 200: `404 {…}`. Several answers for a
// request, one per line, are given one after the other and the last one from
// then on. The workspace is called Shop.
func play(t *testing.T, answers map[string]string) *played {
	t.Helper()
	p := &played{answers: map[string][]string{}}
	if answers["GET /workspaces"] == "" {
		p.answers["GET /workspaces"] = []string{`[{"id":"` + testWorkspace + `","name":"Shop","role":"owner"}]`}
	}
	for what, text := range answers {
		p.answers[what] = strings.Split(text, "\n")
	}
	covServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		what := r.Method + " " + strings.Replace(strings.TrimPrefix(r.URL.Path, "/api/v1"), "/workspaces/"+testWorkspace, "ws", 1)
		list := p.answers[what]
		if what != "GET /workspaces" || answers[what] != "" { // asked for the line that says where a change goes
			p.asked = append(p.asked, asked{strings.TrimSuffix(what+"?"+r.URL.RawQuery, "?"), string(body)})
		}
		if len(list) == 0 {
			t.Errorf("the server was asked %s, which has no answer here", what)
			w.WriteHeader(http.StatusTeapot)
			return
		}
		if len(list) > 1 {
			p.answers[what] = list[1:]
		}
		answer := list[0]
		w.Header().Set("Content-Type", "application/json")
		if p.version != "" {
			w.Header().Set(VersionHeader, p.version)
		}
		if code, rest, _ := strings.Cut(answer, " "); len(code) == 3 {
			if status, err := strconv.Atoi(code); err == nil {
				w.WriteHeader(status)
				answer = rest
			}
		}
		_, _ = io.WriteString(w, answer)
	})
	return p
}

// took is what was asked since the last time.
func (p *played) took() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, a := range p.asked {
		out = append(out, a.what)
	}
	p.asked = nil
	return out
}

// sent is the body of the last request of this kind, read from JSON.
func (p *played) sent(t *testing.T, what string) map[string]any {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, a := range slices.Backward(p.asked) {
		if a.what == what {
			var m map[string]any
			if err := json.Unmarshal([]byte(a.body), &m); err != nil {
				t.Fatalf("%s sent %q: %v", what, a.body, err)
			}
			return m
		}
	}
	t.Fatalf("%s was not asked: %v", what, p.asked)
	return nil
}

// refusing is an error answer of the server.
func refusing(status int, message string) string {
	b, _ := json.Marshal(map[string]any{"error": map[string]string{"code": "x", "message": message}})
	return strconv.Itoa(status) + " " + string(b)
}

// typeIn gives the next commands this standard input.
func typeIn(t *testing.T, text string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; f.Close() })
}

// atTerminal answers the next questions with these lines, as somebody at a
// terminal would. What is asked without showing it takes a line of its own.
func atTerminal(t *testing.T, lines ...string) {
	t.Helper()
	oldTerminal, oldHidden := terminal, readHidden
	t.Cleanup(func() { terminal, readHidden = oldTerminal, oldHidden })
	somebody := &typist{lines}
	terminal = func() (io.Reader, bool) { return somebody, true }
	readHidden = func(prompt string) (string, error) {
		_, _ = io.WriteString(stderr, prompt+": \n")
		return somebody.next(), nil
	}
}

// typist is somebody at a terminal, who types a line each time one is waited
// for: Enter alone when there is nothing left to say.
type typist struct{ lines []string }

func (s *typist) next() string {
	if len(s.lines) == 0 {
		return ""
	}
	line := s.lines[0]
	s.lines = s.lines[1:]
	return line
}

func (s *typist) Read(p []byte) (int, error) { return copy(p, s.next()+"\n"), nil }

// noTerminal is a script: there is nobody to ask.
func noTerminal(t *testing.T) {
	t.Helper()
	oldTerminal, oldHidden := terminal, readHidden
	terminal = func() (io.Reader, bool) { return os.Stdin, false }
	readHidden = func(string) (string, error) { return "", errNoTerminal }
	t.Cleanup(func() { terminal, readHidden = oldTerminal, oldHidden })
}

// covServer answers with handle, and is the server of the next commands.
func covServer(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(handle))
	t.Cleanup(srv.Close)
	scratch(t)
	t.Setenv("CAPIFLOW_SERVER", srv.URL)
	t.Setenv("CAPIFLOW_TOKEN", "lf_ok")
	t.Setenv("CAPIFLOW_WORKSPACE", testWorkspace)
	return srv
}

// inFolder writes files into a new folder: path, then what it holds.
func inFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// lines are the lines of a text without their spaces at the end.
func lines(s string) []string {
	var out []string
	for l := range strings.Lines(s) {
		out = append(out, strings.TrimRight(l, " \n"))
	}
	return out
}

// flat joins the words of a text with one space, so a table is compared by
// what it says.
func flat(b string) string { return string(bytes.Join(bytes.Fields([]byte(b)), []byte(" "))) }

// cancelled is the context of a command that was interrupted.
func cancelled(t *testing.T) context.Context {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	return ctx
}
