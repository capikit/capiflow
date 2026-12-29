package capibox_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/changes"
)

func TestNewChecksTheLink(t *testing.T) {
	for link, want := range map[capibox.Link]string{
		{Key: "k"}:                               "write the address",
		{URL: "ftp://192.0.2.10", Key: "k"}:      "is not the address of a capibox",
		{URL: "http://", Key: "k"}:               "is not the address of a capibox",
		{URL: "http://192.0.2.10:7171", Key: ""}: "needs an API key",
	} {
		if _, err := capibox.New(link, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", link, err)
		}
	}
	// What people paste from the browser is enough.
	c, err := capibox.New(capibox.Link{URL: " Box.example.com:7171/containers?x=1 ", Key: "k"}, nil)
	if err != nil || c.URL() != "http://box.example.com:7171" {
		t.Fatalf("%v %v", c, err)
	}
	if !capibox.SameAddress("box.example.com:7171", "http://BOX.example.com:7171/") || capibox.SameAddress("http://a.example.com", "http://b.example.com") || capibox.SameAddress("", "") {
		t.Error("the same address is not told from another")
	}
}

func TestCheck(t *testing.T) {
	ctx := context.Background()
	s := capiboxtest.New(t)
	got, err := s.Client(t).Check(ctx)
	if err != nil || got != (capibox.About{Version: "0.1.0", Workspace: "Shop"}) {
		t.Fatalf("%+v %v", got, err)
	}
	check := func(l capibox.Link) error {
		t.Helper()
		c, err := capibox.New(l, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Check(ctx)
		return err
	}
	if err := check(capibox.Link{URL: s.URL, Key: "cbx_old"}); err == nil || !strings.Contains(err.Error(), "does not know this API key") {
		t.Errorf("a key it does not know: %v", err)
	}
	// Which workspace: the one named, by name or id, or the only one.
	s.Answer("GET /workspaces", []map[string]any{{"id": "ws-1", "name": "Shop"}, {"id": "ws-2", "name": "Lab"}})
	if err := check(s.Link()); err == nil || !strings.Contains(err.Error(), "several workspaces (Shop, Lab)") {
		t.Errorf("several workspaces: %v", err)
	}
	for _, ws := range []string{"shop", "ws-2"} {
		if err := check(capibox.Link{URL: s.URL, Key: capiboxtest.Key, Workspace: ws}); err != nil {
			t.Errorf("%s: %v", ws, err)
		}
	}
	if err := check(capibox.Link{URL: s.URL, Key: capiboxtest.Key, Workspace: "Home"}); err == nil || !strings.Contains(err.Error(), `no workspace called "Home" (it reaches: Shop, Lab)`) {
		t.Errorf("a workspace that is not there: %v", err)
	}
	s.Answer("GET /workspaces", []map[string]any{{"id": "system", "name": "System"}})
	if err := check(s.Link()); err == nil || !strings.Contains(err.Error(), "reaches no workspace") {
		t.Errorf("none but its own: %v", err)
	}
	s.Answer("GET /health", map[string]any{"hello": 1})
	if err := check(s.Link()); err == nil || !strings.Contains(err.Error(), "is not a capibox") {
		t.Errorf("another program: %v", err)
	}
	s.Answer("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
		_, _ = io.WriteString(w, "<html>")
	})
	if err := check(s.Link()); err == nil || !strings.Contains(err.Error(), "answered 418, which is not how a capibox answers") {
		t.Errorf("a page: %v", err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	if err := check(capibox.Link{URL: gone.URL, Key: "k"}); err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("nobody there: %v", err)
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Client(t).Check(stopped); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

func TestObjects(t *testing.T) {
	ctx := context.Background()
	s := capiboxtest.New(t)
	api := map[string]any{"kind": "container", "name": "api", "image": "local/shop", "copies": 2, "meta": map[string]any{"createdAt": "x"},
		"status": map[string]any{"state": "ready", "summary": "2/2 ready"}}
	s.Answer("GET /infra/container", []any{api})
	s.Answer("GET /infra/container/api", api)
	c := s.Client(t)
	want := capibox.Object{Kind: "container", Name: "api", Spec: map[string]any{"image": "local/shop", "copies": 2.0}, Status: capibox.Status{State: "ready", Summary: "2/2 ready"}}
	if got, err := c.Get(ctx, "container", "api"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("get: %+v %v", got, err)
	}
	if got, err := c.List(ctx, "container"); err != nil || !reflect.DeepEqual(got, []capibox.Object{want}) {
		t.Errorf("list: %+v %v", got, err)
	}
	_, err := c.Get(ctx, "container", "site")
	if !errors.Is(err, capibox.ErrNotFound) || err.Error() != `the capibox has no container called "site" in the workspace Shop` {
		t.Errorf("one that is not there: %v", err)
	}
	s.Answer("GET /infra/container", "{")
	if _, err := c.List(ctx, "container"); err == nil || !strings.Contains(err.Error(), "stopped answering") {
		t.Errorf("half an answer: %v", err)
	}
	s.Answer("POST /infra/container/api/actions/restart", capiboxtest.Refusal{Status: 403, Code: "forbidden", Message: "only an editor can do this"})
	if err := c.Act(ctx, "container", "api", "restart", nil, nil); err == nil || err.Error() != "the API key of the capibox may not do this: only an editor can do this" {
		t.Errorf("a key that may not: %v", err)
	}
	s.Answer("POST /infra/container/api/actions/restart", map[string]any{"revision": 4})
	var out struct{ Revision int }
	if err := c.Act(ctx, "container", "api", "restart", map[string]any{"a": 1}, &out); err != nil || out.Revision != 4 {
		t.Errorf("act: %+v %v", out, err)
	}
	if asked := s.Asked(); asked[len(asked)-1].Body != `{"args":{"a":1}}` {
		t.Errorf("asked %+v", asked[len(asked)-1])
	}
}

func TestApply(t *testing.T) {
	ctx := context.Background()
	s := capiboxtest.New(t)
	c := s.Client(t)
	s.Answer("POST /infra/apply", map[string]any{"results": []any{
		map[string]any{"kind": "container", "name": "api", "action": "updated", "changes": []any{map[string]any{"field": "copies", "before": 1, "after": 2}}},
		map[string]any{"kind": "volume", "name": "data", "action": "unchanged"}}})
	got, err := c.Apply(ctx, "kind: container\nname: api\n", capibox.ApplyOpts{DryRun: true})
	want := []capibox.Applied{{Kind: "container", Name: "api", Action: "updated", Changes: []changes.Change{{Field: "copies", Before: 1.0, After: 2.0}}}, {Kind: "volume", Name: "data", Action: "unchanged"}}
	if err != nil || !reflect.DeepEqual(got, want) || !got[0].Changed() || got[1].Changed() {
		t.Errorf("%+v %v", got, err)
	}
	// The secrets are always said: none is not the same as any.
	if a := s.Asked(); a[0].Body != `{"dryRun":true,"secrets":[],"yaml":"kind: container\nname: api\n"}` {
		t.Errorf("asked %s", a[0].Body)
	}
	// What was done before an error comes with it.
	s.Answer("POST /infra/apply", capiboxtest.Refusal{Status: 400, Code: "invalid", Message: "image: required", Resource: "container/api",
		Done: []map[string]any{{"kind": "volume", "name": "data", "action": "created"}}})
	got, err = c.Apply(ctx, "x", capibox.ApplyOpts{Secrets: []string{"db"}})
	var e *capibox.Error
	if len(got) != 1 || !errors.As(err, &e) || e.Resource != "container/api" || err.Error() != "container/api: image: required" {
		t.Errorf("%+v %v", got, err)
	}
	s.Answer("POST /infra/apply", "nothing like it")
	if _, err := c.Apply(ctx, "x", capibox.ApplyOpts{}); err == nil || !strings.Contains(err.Error(), "not how a capibox answers") {
		t.Errorf("another answer: %v", err)
	}
	s.Close()
	if _, err := c.Apply(ctx, "x", capibox.ApplyOpts{}); err == nil || !strings.Contains(err.Error(), "cannot be reached") {
		t.Errorf("gone: %v", err)
	}
}

func TestWait(t *testing.T) {
	s := capiboxtest.New(t)
	c := s.Client(t)
	// It says it is alive with empty lines while it waits.
	s.Answer("POST /infra/job/report/actions/wait", "\n\n"+`{"works":false,"state":"failed","problem":"it ended with code 2","run":{"id":"r1","status":"error","exitCode":2,"attempt":3,"attempts":3,"output":"no"}}`)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	w, err := c.Wait(ctx, "job", "report", "r1")
	if err != nil || w.Works || w.Problem == "" || w.Run == nil || w.Run.ExitCode != 2 || w.Run.Attempts != 3 {
		t.Fatalf("%+v %v", w, err)
	}
	var asked struct {
		Args struct {
			TimeoutSec int
			Run        string
		}
	}
	if err := json.Unmarshal([]byte(s.Asked()[0].Body), &asked); err != nil || asked.Args.Run != "r1" || asked.Args.TimeoutSec < 80 || asked.Args.TimeoutSec > 90 {
		t.Errorf("asked %+v %v", asked, err)
	}
	if _, err := c.Wait(context.Background(), "job", "ghost", ""); !errors.Is(err, capibox.ErrNotFound) {
		t.Errorf("one that is not there: %v", err)
	}
	if body := s.Asked()[1].Body; !strings.Contains(body, `"timeoutSec":86400`) {
		t.Errorf("with no end: %s", body)
	}
}

func TestVolumes(t *testing.T) {
	ctx := context.Background()
	s := capiboxtest.New(t)
	c := s.Client(t)
	s.Answer("POST /infra/volume", map[string]any{"action": "created"})
	const put = "PUT /volumes/src/files/archive?path=web&strip=1"
	s.Answer(put, map[string]any{"files": 3, "bytes": 120})
	got, err := c.Unpack(ctx, "src", "web", 1, strings.NewReader("archive"))
	if err != nil || got != (capibox.Unpacked{Files: 3, Bytes: 120}) {
		t.Fatalf("%+v %v", got, err)
	}
	if want := []string{"GET /infra/volume/src", "POST /infra/volume", put}; !slices.Equal(s.Names(), want) || s.Asked()[2].Body != "archive" {
		t.Errorf("asked %q", s.Asked())
	}
	// One that is there is not made again.
	s.Answer("GET /infra/volume/src", map[string]any{"kind": "volume", "name": "src"})
	s.Answer(put, capiboxtest.Refusal{Status: 400, Code: "invalid", Message: "this is not a .tar.gz archive"})
	if _, err := c.Unpack(ctx, "src", "web", 1, strings.NewReader("x")); err == nil || err.Error() != "this is not a .tar.gz archive" {
		t.Errorf("refused: %v", err)
	}
	if n := len(s.Asked()); n != 5 {
		t.Errorf("%d requests: %q", n, s.Names())
	}
	s.Answer("GET /infra/volume/src", capiboxtest.Refusal{Status: 500, Code: "internal", Message: "something went wrong"})
	if _, err := c.Unpack(ctx, "src", "web", 1, strings.NewReader("x")); err == nil || err.Error() != "something went wrong" {
		t.Errorf("broken: %v", err)
	}
	s.Answer("POST /infra/volume", capiboxtest.Refusal{Status: 403, Code: "forbidden", Message: "not allowed"})
	if _, err := c.Unpack(ctx, "new", "", 0, strings.NewReader("x")); err == nil || err.Error() != "the API key of the capibox may not do this" {
		t.Errorf("a volume that may not be made: %v", err)
	}

	s.Answer("GET /volumes/src/files/content?path=a.mp4", func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.mp4", time.Time{}, bytes.NewReader([]byte("0123456789")))
	})
	resp, err := c.File(ctx, "src", "a.mp4", http.Header{"Range": {"bytes=2-4"}})
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "234" || resp.StatusCode != http.StatusPartialContent {
		t.Errorf("part of a file: %q %d", b, resp.StatusCode)
	}
}

func TestOnce(t *testing.T) {
	ctx := context.Background()
	s := capiboxtest.New(t)
	c := s.Client(t)
	s.Answer("POST /run", `{"message":"pulling alpine:3"}

{"stream":"stdout","text":"one\n"}
{"stream":"stderr","text":"careful\n"}
{"stream":"stdout","text":"AP8=","encoding":"base64"}
{"exitCode":3,"durationMs":12}
`)
	var said, wrote []string
	got, err := c.Once(ctx, capibox.Once{Image: "alpine:3", Command: []string{"sh", "-c", "x"}, Env: map[string]string{"A": "1"},
		Volumes: []string{"data:/data:ro"}, Files: map[string][]byte{"/run/b": []byte("2"), "/run/a": []byte("1")}, Stdin: "in", WorkDir: "/tmp",
		Network: "none", Registry: "ghcr", MemoryMB: 64, CPUs: 0.5, Timeout: 90 * time.Second},
		func(m string) { said = append(said, m) }, func(stream, text string) { wrote = append(wrote, stream+":"+text) })
	if err != nil || !reflect.DeepEqual(got, capibox.Ended{Stdout: "one\n\x00\xff", Stderr: "careful\n", ExitCode: 3}) {
		t.Fatalf("%+v %v", got, err)
	}
	if !slices.Equal(said, []string{"pulling alpine:3"}) || !slices.Equal(wrote, []string{"stdout:one\n", "stderr:careful\n", "stdout:\x00\xff"}) {
		t.Errorf("said %q, wrote %q", said, wrote)
	}
	want := `{"command":["sh","-c","x"],"cpus":0.5,"env":{"A":"1"},"files":[{"path":"/run/a","content":"1"},{"path":"/run/b","content":"2"}],"image":"alpine:3","memoryMb":64,"network":"none","registry":"ghcr","stdin":"in","timeoutSec":90,"volumes":["data:/data:ro"],"workDir":"/tmp"}`
	if body := s.Asked()[0].Body; body != want {
		t.Errorf("asked\n%s\nwant\n%s", body, want)
	}

	s.Answer("POST /run", `{"stream":"stderr","text":"half"}`+"\n"+`{"exitCode":-1,"error":"it passed its time limit of 1s"}`)
	got, err = c.Once(ctx, capibox.Once{Image: "alpine:3"}, nil, nil)
	var bad *capibox.ErrOnce
	if !errors.As(err, &bad) || err.Error() != "it passed its time limit of 1s" || got.Stderr != "half" || got.ExitCode != -1 {
		t.Errorf("out of time: %+v %v", got, err)
	}
	if body := s.Asked()[1].Body; body != `{"image":"alpine:3"}` {
		t.Errorf("only an image: %s", body)
	}
	s.Answer("POST /run", capiboxtest.Refusal{Status: 400, Code: "invalid", Message: "image: required"})
	if _, err := c.Once(ctx, capibox.Once{}, nil, nil); err == nil || err.Error() != "image: required" {
		t.Errorf("refused: %v", err)
	}
	s.Answer("POST /run", `{"stream":"stdout","text":"a"}`+"\n")
	if _, err := c.Once(ctx, capibox.Once{Image: "x"}, nil, nil); err == nil || !strings.Contains(err.Error(), "stopped answering while the container ran") {
		t.Errorf("cut short: %v", err)
	}
	stop, cancel := context.WithCancel(ctx)
	s.Answer("POST /run", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"message":"starting"}`)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	if _, err := c.Once(stop, capibox.Once{Image: "x"}, func(string) { cancel() }, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

// Of what a program writes, only so much is kept, and it says so.
func TestOnceKeepsSoMuch(t *testing.T) {
	defer capibox.KeepAtMost(5)()
	s := capiboxtest.New(t)
	s.Answer("POST /run", `{"stream":"stdout","text":"1234"}`+"\n"+`{"stream":"stdout","text":"5678"}`+"\n"+`{"exitCode":0}`)
	got, err := s.Client(t).Once(context.Background(), capibox.Once{Image: "x"}, nil, nil)
	if err != nil || got.Stdout != "12345" || !got.Cut {
		t.Errorf("%+v %v", got, err)
	}
}
