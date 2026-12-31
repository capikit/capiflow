package script

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/containers"
)

// runHarness runs a wrapped-protocol harness with a local interpreter, the
// same way the container does, to test the harness itself.
func runHarness(t *testing.T, bin, harnessName, harness, file, code string) (any, error, []string) {
	t.Helper()
	if _, err := exec.LookPath(bin); err != nil {
		t.Skipf("%s not installed", bin)
	}
	dir := t.TempDir()
	in, _ := json.Marshal(PythonRequest{Items: []map[string]any{{"n": 1.0}, {"n": 2.0}}, Vars: map[string]any{"k": "v"}})
	must(t, os.WriteFile(filepath.Join(dir, "input.json"), in, 0o644))
	must(t, os.WriteFile(filepath.Join(dir, file), []byte(code), 0o644))
	must(t, os.WriteFile(filepath.Join(dir, harnessName), []byte(harness), 0o644))
	args := []string{filepath.Join(dir, harnessName), filepath.Join(dir, "input.json"), filepath.Join(dir, file)}
	if bin == "python3" {
		args = append([]string{"-I"}, args...)
	}
	out, err := exec.Command(bin, args...).Output()
	if err != nil {
		t.Fatalf("%s: %v", bin, err)
	}
	var logs []string
	v, err := parseWrapped(bin, out, "", func(s string) { logs = append(logs, s) })
	return v, err, logs
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestNodeHarness(t *testing.T) {
	v, err, logs := runHarness(t, "node", "harness.js", nodeHarness, "main.js",
		"console.log('n =', items.length, {a: vars.k})\nawait new Promise(r => setTimeout(r, 5))\nreturn items.map(i => ({json: {double: i.json.n * 2}}))")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	if string(b) != `[{"json":{"double":2}},{"json":{"double":4}}]` || len(logs) != 1 || logs[0] != `n = 2 {"a":"v"}` {
		t.Fatalf("got %s logs %v", b, logs)
	}
	_, err, _ = runHarness(t, "node", "harness.js", nodeHarness, "main.js", "const x = 1\n\nnull.boom")
	if err == nil || !strings.HasPrefix(err.Error(), "line 3: TypeError") {
		t.Fatalf("want a line-3 TypeError, got %v", err)
	}
}

func TestPythonRunnerFileMode(t *testing.T) {
	v, err, _ := runHarness(t, "python3", "runner.py", pythonRunner, "main.py",
		"print('hi', vars['k'])\nreturn [{'json': {'sum': sum(i['json']['n'] for i in items)}}]")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(v)
	if string(b) != `[{"json":{"sum":3}}]` {
		t.Fatalf("got %s", b)
	}
}

func TestMergeRuntimes(t *testing.T) {
	rs, err := MergeRuntimes([]Runtime{{ID: "python", Image: "python:3.12-slim", Cmd: []string{"python3", "-I", "/capiflow/runner.py", "{input}", "{file}"}, Protocol: "wrapped", File: "main.py"},
		{ID: "lua", Image: "nickblah/lua", Cmd: []string{"lua", "{file}"}}})
	if err != nil {
		t.Fatal(err)
	}
	m := RuntimeMap(rs)
	if m["python"].Image != "python:3.12-slim" || m["python"].harness["runner.py"] == "" {
		t.Fatal("python override should keep the harness")
	}
	if m["lua"].Protocol != "stdio" || m["lua"].Label != "lua" {
		t.Fatalf("lua defaults: %+v", m["lua"])
	}
	if _, err := MergeRuntimes([]Runtime{{ID: "javascript", Image: "x", Cmd: []string{"x"}}}); err == nil {
		t.Fatal("javascript is reserved")
	}
}

// place answers what a test tells it to and keeps the program it was given.
type place struct {
	out Output
	err error
	got Program
}

func (p *place) Once(_ context.Context, prog Program, say func(string)) (Output, error) {
	p.got = prog
	say("Downloading the image")
	return p.out, p.err
}

func TestRunner(t *testing.T) {
	ctx := context.Background()
	rt := Runtime{ID: "sh", Label: "Shell", Image: "alpine:3", File: "main.sh", Cmd: []string{"sh", "{file}", "{input}"}, Env: []string{"A=1", "odd"}}
	on := &place{out: Output{Stdout: ` [{"json":{"ok":true}}] `, Stderr: "one\ntwo\n"}}
	var logs []string
	run := func(r Runner, rt Runtime) (any, error) {
		logs = nil
		r.On = on
		return r.Run(ctx, rt, "echo", PythonRequest{Code: "not sent twice", Items: []map[string]any{{"n": 1.0}}}, map[string]string{"l": "1"}, func(s string) { logs = append(logs, s) })
	}
	v, err := run(Runner{}, rt)
	must(t, err)
	if b, _ := json.Marshal(v); string(b) != `[{"json":{"ok":true}}]` || strings.Join(logs, "|") != "Downloading the image|one|two" {
		t.Errorf("got %s, logs %q", b, logs)
	}
	p := on.got
	if p.Image != "alpine:3" || strings.Join(p.Cmd, " ") != "sh /capiflow/main.sh /capiflow/input.json" || p.Env["A"] != "1" || p.Env["HOME"] != "/tmp" || len(p.Env) != 2 ||
		p.Network || p.MemoryMB != 512 || p.CPUs != 1 || p.Timeout != 5*time.Minute || p.Labels["l"] != "1" ||
		string(p.Files["/capiflow/main.sh"]) != "echo" || !strings.HasPrefix(string(p.Files["/capiflow/input.json"]), `{"code":"","items":[{"n":1}]`) {
		t.Errorf("program %+v", p)
	}
	rt.Network = true
	if _, err = run(Runner{Timeout: time.Second, MemoryMB: 64, CPUs: 2}, rt); err != nil || !on.got.Network || on.got.Timeout != time.Second || on.got.MemoryMB != 64 || on.got.CPUs != 2 {
		t.Errorf("limits of its own: %+v %v", on.got, err)
	}
	on.out = Output{}
	if v, err = run(Runner{}, rt); err != nil || len(v.([]any)) != 0 {
		t.Errorf("nothing written: %v %v", v, err)
	}
	for want, was := range map[string]place{
		"Shell code timed out after 5m0s":                {err: ErrTooLong},
		"Shell: no image":                                {err: errors.New("no image")},
		"Shell code wrote more than a step can pass on":  {out: Output{Cut: true}},
		"Shell program exited with code 4: nope":         {out: Output{ExitCode: 4, Stderr: "nope\n"}},
		`Shell program must print JSON on stdout (got "`: {out: Output{Stdout: "hello"}},
	} {
		on.out, on.err = was.out, was.err
		if _, err := run(Runner{}, rt); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	// A language with a harness answers through it.
	on.out, on.err = Output{Stdout: `{"result":[1],"logs":"hi"}`}, nil
	if v, err = run(Runner{}, RuntimeMap(BuiltinRuntimes())["python"]); err != nil || len(v.([]any)) != 1 || logs[len(logs)-1] != "hi" {
		t.Errorf("python: %v %v, logs %q", v, err, logs)
	}
	if on.got.Files["/capiflow/runner.py"] == nil {
		t.Errorf("its harness is not there: %v", on.got.Files)
	}
}

func TestOnCapibox(t *testing.T) {
	s := capiboxtest.New(t)
	s.Answer("POST /run", `{"stream":"stdout","text":"[]"}`+"\n"+`{"stream":"stderr","text":"x"}`+"\n"+`{"exitCode":2}`)
	on := OnCapibox{s.Client(t)}
	p := Program{Image: "alpine:3", Cmd: []string{"sh"}, Files: map[string][]byte{"/capiflow/a": []byte("1")}, MemoryMB: 64, CPUs: 1, Timeout: time.Minute}
	got, err := on.Once(context.Background(), p, func(string) {})
	if err != nil || got != (Output{Stdout: "[]", Stderr: "x", ExitCode: 2}) {
		t.Fatalf("%+v %v", got, err)
	}
	if b := s.Asked()[0].Body; b != `{"command":["sh"],"cpus":1,"files":[{"path":"/capiflow/a","content":"1"}],"image":"alpine:3","memoryMb":64,"network":"none","timeoutSec":60,"workDir":"/tmp"}` {
		t.Errorf("asked %s", b)
	}
	p.Network = true
	s.Answer("POST /run", `{"exitCode":-1,"error":"it passed its time limit of 1m0s"}`)
	if _, err = on.Once(context.Background(), p, func(string) {}); !errors.Is(err, ErrTooLong) || strings.Contains(s.Asked()[1].Body, "network") {
		t.Errorf("out of time: %v", err)
	}
	s.Answer("POST /run", `{"exitCode":-1,"error":"the image is not there"}`)
	if _, err = on.Once(context.Background(), p, func(string) {}); err == nil || errors.Is(err, ErrTooLong) || err.Error() != "the image is not there" {
		t.Errorf("another reason: %v", err)
	}
}

// What the code gets in Docker: the image is downloaded once, and the container
// has no rights and no network, and is removed at the end.
func TestWhatDockerIsAsked(t *testing.T) {
	var (
		mu    sync.Mutex
		asked []string
		there bool
		made  struct {
			Image, User string
			HostConfig  struct{ NetworkMode string }
		}
	)
	hang := make(chan struct{})
	slow := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.Path)
		wait := slow && r.URL.Path == "/containers/job/wait"
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /images/ruby:3/json":
			if !there {
				w.WriteHeader(http.StatusNotFound)
			}
		case "POST /images/create":
			there = true
		case "POST /containers/create":
			if err := json.NewDecoder(r.Body).Decode(&made); err != nil {
				t.Error(err)
			}
			io.WriteString(w, `{"Id":"job"}`)
		case "POST /containers/job/wait":
			if wait {
				mu.Unlock()
				<-hang
				mu.Lock()
			}
			io.WriteString(w, `{"StatusCode":3}`)
		case "GET /containers/job/logs":
			io.WriteString(w, "\x01\x00\x00\x00\x00\x00\x00\x02hi")
		case "GET /containers/job/json":
			io.WriteString(w, `{}`)
		}
	}))
	defer srv.Close()
	defer close(hang)
	cli, err := containers.New(srv.URL)
	must(t, err)
	on := OnDocker{cli}
	p := Program{Image: "ruby:3", Cmd: []string{"ruby", "main.rb"}, Files: map[string][]byte{"main.rb": []byte("puts 1")}, Timeout: time.Minute}
	var said []string
	say := func(s string) { said = append(said, s) }
	for range 2 {
		if out, err := on.Once(t.Context(), p, say); err != nil || out.Stdout != "hi" || out.ExitCode != 3 {
			t.Fatalf("%+v %v", out, err)
		}
	}
	if len(said) != 1 || !strings.Contains(said[0], "ruby:3") {
		t.Errorf("said %q", said)
	}
	if made.Image != "ruby:3" || made.User != "65534:65534" || made.HostConfig.NetworkMode != "none" {
		t.Errorf("made %+v", made)
	}
	mu.Lock()
	slow = true
	mu.Unlock()
	p.Timeout = 50 * time.Millisecond
	if _, err := on.Once(t.Context(), p, say); !errors.Is(err, ErrTooLong) {
		t.Errorf("out of time: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if last := asked[len(asked)-1]; last != "DELETE /containers/job" {
		t.Errorf("the container stayed: %q", last)
	}
}

// TestOnDocker runs code in Docker with an image already present locally
// (nothing is downloaded).
func TestOnDocker(t *testing.T) {
	img := os.Getenv("CAPIFLOW_TEST_DOCKER_IMAGE")
	if img == "" {
		t.Skip("set CAPIFLOW_TEST_DOCKER_IMAGE to an image present locally")
	}
	cli, err := containers.New(os.Getenv("CAPIFLOW_TEST_DOCKER_HOST"))
	must(t, err)
	r := &Runner{On: OnDocker{cli}, Timeout: time.Minute}
	rt := Runtime{ID: "sh", Label: "Shell", Image: img, File: "main.sh", Cmd: []string{"sh", "{file}"}}
	var logs []string
	v, err := r.Run(context.Background(), rt,
		`echo "items: $(cat /capiflow/input.json | head -c 20)" >&2; whoami >&2; (getent hosts example.com >/dev/null 2>&1 && echo net >&2) || echo nonet >&2; echo '[{"json":{"ok":true}}]'`,
		PythonRequest{Items: []map[string]any{{"a": 1.0}}}, nil, func(s string) { logs = append(logs, s) })
	must(t, err)
	b, _ := json.Marshal(v)
	if string(b) != `[{"json":{"ok":true}}]` {
		t.Fatalf("got %s", b)
	}
	joined := strings.Join(logs, "|")
	if !strings.Contains(joined, `items: {"code":"","items`) || !strings.Contains(joined, "nobody") || !strings.Contains(joined, "nonet") {
		t.Fatalf("logs: %v", logs)
	}
	if _, err = r.Run(context.Background(), rt, "echo nope >&2; exit 4", PythonRequest{}, nil, func(string) {}); err == nil || !strings.Contains(err.Error(), "exited with code 4") {
		t.Fatalf("want exit 4, got %v", err)
	}
	r.Timeout = 2 * time.Second
	if _, err = r.Run(context.Background(), rt, "sleep 30", PythonRequest{}, nil, func(string) {}); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("want a time limit, got %v", err)
	}
}
