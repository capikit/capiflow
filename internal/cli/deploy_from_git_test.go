package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/docs"
	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/manifest"
)

// gitHost is a made-up git host with one private repository, harbor/shop:
// the files of each commit, for whoever sends the token.
type gitHost struct {
	*httptest.Server
	mu      sync.Mutex
	commits map[string]map[string]string
}

const (
	gitToken  = "made-up-token"
	gitSecret = "made-up-secret"
)

func newGitHost(t *testing.T) *gitHost {
	h := &gitHost{commits: map[string]map[string]string{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		commit, ok := strings.CutPrefix(r.URL.Path, "/api/v3/repos/harbor/shop/tarball/")
		h.mu.Lock()
		files := h.commits[commit]
		h.mu.Unlock()
		if !ok || files == nil || r.Header.Get("Authorization") != "Bearer "+gitToken {
			http.NotFound(w, r)
			return
		}
		gz := gzip.NewWriter(w)
		tw := tar.NewWriter(gz)
		for name, text := range files {
			_ = tw.WriteHeader(&tar.Header{Name: "shop/" + name, Mode: 0o644, Size: int64(len(text)), Typeflag: tar.TypeReg})
			_, _ = tw.Write([]byte(text))
		}
		_ = tw.Close()
		_ = gz.Close()
	}))
	t.Cleanup(h.Close)
	return h
}

// call tells the server of a commit, as the host's webhook does, signed with
// secret.
func (h *gitHost) call(m *machine, commit, secret string) (status int, answer map[string]any) {
	m.t.Helper()
	body, _ := json.Marshal(map[string]any{"ref": "refs/heads/main", "after": commit, "repository": map[string]any{
		"full_name": "harbor/shop", "html_url": h.URL + "/harbor/shop", "clone_url": h.URL + "/harbor/shop.git"}})
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req, _ := http.NewRequest("POST", "http://127.0.0.1:"+m.port+"/webhook/shop-code", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", "push")
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		m.t.Fatal(err)
	}
	defer res.Body.Close()
	_ = json.NewDecoder(res.Body).Decode(&answer)
	return res.StatusCode, answer
}

// push puts a commit in the repository, tells the server, and answers how the
// run it started ended.
func (h *gitHost) push(m *machine, ws, commit string, files map[string]string) map[string]any {
	m.t.Helper()
	h.mu.Lock()
	h.commits[commit] = files
	h.mu.Unlock()
	status, out := h.call(m, commit, gitSecret)
	id := str(out, "executionId")
	if id == "" {
		m.t.Fatalf("the push started no run: %d %v", status, out)
	}
	for range 600 {
		run := m.call("GET", "/workspaces/"+ws+"/executions/"+id, nil)
		if s := str(run, "status"); s != "queued" && s != "running" {
			return run
		}
		time.Sleep(50 * time.Millisecond)
	}
	m.t.Fatal("the run did not end")
	return nil
}

// told is what each step of a run passed on, by its name.
func told(run map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	steps, _ := run["nodeRuns"].([]any)
	for _, s := range steps {
		s := s.(map[string]any)
		ports, _ := s["output"].(map[string]any)
		items, _ := ports["main"].([]any)
		for _, it := range items {
			out[str(s, "nodeName")] = append(out[str(s, "nodeName")], it.(map[string]any))
		}
	}
	return out
}

func whatHappened(run map[string]any) string {
	b, _ := json.MarshalIndent(run["nodeRuns"], "", "  ")
	return fmt.Sprintf("%s %s\n%s", str(run, "status"), str(run, "error"), b)
}

// shopBox is a capibox that has nothing at first. It keeps what it is given
// and writes down what it is told to do.
type shopBox struct {
	*capiboxtest.Server
	mu   sync.Mutex
	has  map[string]map[string]any // KIND/NAME: its fields
	code string                    // the greeting in the code that is in its volume
	did  []string
}

func newShopBox(t *testing.T) *shopBox {
	b := &shopBox{Server: capiboxtest.New(t), has: map[string]map[string]any{}}
	does := func(do func()) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { do(); _, _ = io.WriteString(w, "null") }
	}
	b.Answer("POST /infra/volume", does(func() {
		b.note("volume/shop-code created")
		b.Answer("GET /infra/volume/shop-code", map[string]any{"kind": "volume", "name": "shop-code"})
	}))
	b.Answer("PUT /volumes/shop-code/files/archive?path=src&strip=1", b.unpack)
	b.Answer("POST /infra/apply", b.apply)
	b.Answer("POST /infra/build/shop/actions/run", does(func() { b.note("built from " + b.code) }))
	b.Answer("POST /infra/build/shop/actions/wait", map[string]any{"works": true, "state": "ready", "build": map[string]any{"image": "local/shop:latest", "status": "ready"}})
	b.Answer("GET /infra/build/shop", map[string]any{"kind": "build", "name": "shop", "status": map[string]any{"state": "ready"}})
	ready := map[string]any{"works": true, "state": "ready", "summary": "1/1 ready"}
	b.Answer("GET /infra/container/shop", map[string]any{"kind": "container", "name": "shop", "image": "local/shop", "status": ready})
	b.Answer("POST /infra/container/shop/actions/wait", ready)
	b.Answer("POST /infra/container/shop/actions/restart", does(func() { b.note("container/shop restarted") }))
	return b
}

func (b *shopBox) note(what string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.did = append(b.did, what)
}

// done is what it was told to do since the last time somebody asked.
func (b *shopBox) done() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	did := strings.Join(b.did, ", ")
	b.did = nil
	return did
}

func (b *shopBox) unpack(w http.ResponseWriter, r *http.Request) {
	files := map[string]string{}
	if gz, err := gzip.NewReader(r.Body); err == nil {
		tr := tar.NewReader(gz)
		for h, err := tr.Next(); err == nil; h, err = tr.Next() {
			text, _ := io.ReadAll(tr)
			files[h.Name] = string(text)
		}
	}
	b.code = files["shop/greeting.txt"]
	_ = json.NewEncoder(w).Encode(map[string]any{"files": len(files)})
}

func (b *shopBox) apply(w http.ResponseWriter, r *http.Request) {
	var ask struct {
		YAML   string
		DryRun bool
	}
	_ = json.NewDecoder(r.Body).Decode(&ask)
	b.mu.Lock()
	defer b.mu.Unlock()
	var results []map[string]any
	for _, doc := range manifest.Split([]byte(ask.YAML)) {
		is := map[string]any{}
		_ = yaml.Unmarshal(doc.Text, &is)
		kind, name := str(is, "kind"), str(is, "name")
		thing := kind + "/" + name
		delete(is, "kind")
		delete(is, "name")
		if port, given := is["port"]; given {
			if _, number := port.(int); !number {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "invalid", "message": "port: it is a number", "resource": thing}})
				return
			}
		}
		had, known := b.has[thing]
		differs, action := changes.Between(had, is), "created"
		if known {
			action = "updated"
			if len(differs) == 0 {
				action = "unchanged"
			}
		}
		if !ask.DryRun {
			b.has[thing] = is
			b.did = append(b.did, thing+" "+action)
		}
		results = append(results, map[string]any{"kind": kind, "name": name, "action": action, "changes": differs})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
}

// fromGuide is what the page of the guide on this says to write: the files of
// the repository, and the workflow with what it tells people to fill in.
func fromGuide(t *testing.T) (build, program, workflow string) {
	t.Helper()
	var blocks []string
	for _, p := range docs.GuidePages() {
		if p.Name == "deploy-from-git" {
			for _, m := range guideFence.FindAllStringSubmatch(p.Text, -1) {
				if strings.HasPrefix(m[1], "yaml") {
					blocks = append(blocks, m[2])
				}
			}
		}
	}
	if len(blocks) != 3 {
		t.Fatalf("the page has %d files, not the build, the program and the workflow", len(blocks))
	}
	var flow map[string]any
	if err := yaml.Unmarshal([]byte(blocks[2]), &flow); err != nil {
		t.Fatal(err)
	}
	for _, s := range flow["steps"].([]any) {
		step := s.(map[string]any)
		with := step["with"].(map[string]any)
		switch step["type"] {
		case "trigger.git":
			with["provider"], with["secret"] = "github", gitSecret
		case "git.fetch", "files.apply":
			with["provider"], step["connection"] = "github", "GitHub"
		}
	}
	filled, err := yaml.Marshal(flow)
	if err != nil {
		t.Fatal(err)
	}
	return blocks[0], blocks[1], string(filled)
}

// orders is what the shop keeps and does here: a table, and a workflow that
// writes in it what the program sends.
const orders = `table: orders
columns:
  - {name: item, type: text}
---
workflow: Note an order
steps:
  - {name: An order arrives, type: trigger.webhook, with: {path: new-order, respond: lastNode}}
  - {name: Keep it, type: table.insert, with: {table: orders, values: {item: "{{ $json.body.item }}"}}}
`

// A push to a private repository updates the program and everything the
// repository's files say, there and here, as the guide tells: the first one
// makes it all, the next changes the code and what the files say, and one that
// changes no file says so.
func TestDeployFromGit(t *testing.T) {
	host, box := newGitHost(t), newShopBox(t)
	build, program, workflow := fromGuide(t)
	m := newMachine(t)
	t.Setenv("CAPIFLOW_OUTBOUND_ALLOW", "127.0.0.1/32")
	m.start(crypto.GenerateKey())
	ws := m.signUp()
	for _, c := range []map[string]any{
		{"type": "httpBearer", "name": "GitHub", "data": map[string]any{"token": gitToken}},
		{"type": "capibox", "name": "Server at the office", "data": map[string]any{"url": box.URL, "apiKey": capiboxtest.Key}},
	} {
		m.call("POST", "/workspaces/"+ws+"/credentials", c)
	}
	t.Setenv("CAPIFLOW_SERVER", "http://127.0.0.1:"+m.port)
	t.Setenv("CAPIFLOW_TOKEN", str(m.call("POST", "/api-keys", map[string]any{"name": "laptop"}), "token"))
	t.Setenv("CAPIFLOW_WORKSPACE", ws)
	file := filepath.Join(t.TempDir(), "delivery.yaml")
	if err := errors.Join(os.WriteFile(file, []byte(workflow), 0o600), capiflow(context.Background(), "apply", "-f", file, "--publish")); err != nil {
		t.Fatal(err)
	}

	program = strings.Replace(program, "port: 8080\n", "port: 8080\nenv: {GREETING: first}\n", 1)
	commit := func(greeting, program, orders string) map[string]string {
		return map[string]string{"Dockerfile": "FROM scratch\n", "greeting.txt": greeting,
			"deploy/build.yaml": build, "deploy/shop.yaml": program, "deploy/orders.yaml": orders}
	}
	// deployed checks what a push did in the capibox and what the step that
	// applies the whole folder says of each thing.
	deployed := func(run map[string]any, there, says string) map[string][]map[string]any {
		t.Helper()
		if str(run, "status") != "success" {
			t.Fatalf("the run: %s", whatHappened(run))
		}
		if did := box.done(); did != there {
			t.Errorf("the capibox did: %s\nwant: %s", did, there)
		}
		steps := told(run)
		var said []string
		for _, it := range steps["What the repository says"] {
			said = append(said, fmt.Sprintf("%v/%v %v", it["kind"], it["name"], it["action"]))
		}
		if got := strings.Join(said, ", "); got != says {
			t.Errorf("the step says: %s\nwant: %s", got, says)
		}
		return steps
	}

	if status, answer := host.call(m, "c0", "another secret"); status != http.StatusUnauthorized || answer["executionId"] != nil {
		t.Errorf("a push that is not signed with the secret: %d %v", status, answer)
	}

	steps := deployed(host.push(m, ws, "c1", commit("one", program, orders)),
		"volume/shop-code created, build/shop created, built from one, build/shop unchanged, container/shop created, domain/shop.example.com created, container/shop restarted",
		"build/shop unchanged, container/shop created, domain/shop.example.com created, table/orders created, workflow/Note an order created")
	// Five things applied lead to one restart.
	if r := steps["Put it to work"]; len(r) != 1 || r[0]["state"] != "ready" {
		t.Errorf("after the files: %v", r)
	}
	// What the files made here works.
	res, err := http.Post("http://127.0.0.1:"+m.port+"/webhook/new-order", "application/json", strings.NewReader(`{"item": "coffee"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if rows := fmt.Sprint(m.call("GET", "/workspaces/"+ws+"/tables/orders/rows", nil)); !strings.Contains(rows, "coffee") {
		t.Errorf("the workflow of the files wrote nothing: %d, %s", res.StatusCode, rows)
	}

	const same = "build/shop unchanged, built from two, build/shop unchanged, container/shop %s, domain/shop.example.com unchanged, container/shop restarted"
	program = strings.Replace(program, "first", "second", 1)
	more := strings.Replace(orders, "type: text}\n", "type: text}\n  - {name: size, type: text}\n", 1)
	steps = deployed(host.push(m, ws, "c2", commit("two", program, more)), fmt.Sprintf(same, "updated"),
		"build/shop unchanged, container/shop updated, domain/shop.example.com unchanged, table/orders updated, workflow/Note an order unchanged")
	for i, want := range map[int]string{1: `deploy/shop.yaml: ~ env.GREETING: "first" -> "second"`, 3: `deploy/orders.yaml: + columns.size: "text"`} {
		if it := steps["What the repository says"][i]; fmt.Sprintf("%v: %v", it["file"], it["detail"]) != want {
			t.Errorf("of %v it says %v: %v, want %s", it["name"], it["file"], it["detail"], want)
		}
	}

	deployed(host.push(m, ws, "c3", commit("two", program, more)), fmt.Sprintf(same, "unchanged"),
		"build/shop unchanged, container/shop unchanged, domain/shop.example.com unchanged, table/orders unchanged, workflow/Note an order unchanged")

	// The changes are in the activity as the workflow's: those here on behalf of
	// who published it, those of the capibox with the key of its connection.
	activity := func() string {
		var log []string
		for _, e := range m.call("GET", "/workspaces/"+ws+"/audit?limit=200", nil)["items"].([]any) {
			e := e.(map[string]any)
			if with, _ := e["details"].(map[string]any); e["actor"] == "workflow" && with["node"] == "What the repository says" {
				log = append(log, strings.TrimSpace(fmt.Sprintf("%v %v %s", e["action"], e["targetName"], str(e, "userName"))))
			}
		}
		slices.Reverse(log)
		return strings.Join(log, "\n")
	}
	const changed = `capibox.container.created shop
capibox.domain.created shop.example.com
table.create orders Ana
workflow.apply Note an order Ana
workflow.publish Note an order Ana
capibox.container.updated shop
table.alter orders Ana`
	if got := activity(); got != changed {
		t.Errorf("the activity:\n%s\nwant:\n%s", got, changed)
	}

	// Files with mistakes stop the run before anything changed, there and
	// here, and each mistake is said with its file.
	run := host.push(m, ws, "c4", commit("four", strings.Replace(program, "port: 8080", "port: many", 1), strings.Replace(more, "table.insert", "table.insrt", 1)))
	if did := box.done(); str(run, "status") != "error" || did != "build/shop unchanged, built from four" || activity() != changed {
		t.Errorf("files with mistakes: %s\nthe capibox did: %s", whatHappened(run), did)
	}
	for _, want := range []string{"deploy/shop.yaml, document 1: container/shop: port: it is a number", `deploy/orders.yaml, document 2 (workflow/Note an order): line 9: step "Keep it"`} {
		if !strings.Contains(fmt.Sprint(run["nodeRuns"]), want) {
			t.Errorf("the run does not say %q: %s", want, whatHappened(run))
		}
	}
}
