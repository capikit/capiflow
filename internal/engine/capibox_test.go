package engine_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/eventbus"
	"github.com/capikit/capiflow/internal/netguard"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/nodes/core"
	"github.com/capikit/capiflow/internal/nodes/native"
	"github.com/capikit/capiflow/internal/script"
	"github.com/capikit/capiflow/internal/store"
)

// connect makes a connection to a capibox in a workspace.
func connect(t *testing.T, st *store.Store, vault *crypto.Vault, ws, name string, box *capiboxtest.Server) string {
	t.Helper()
	data, err := vault.EncryptJSON(context.Background(), ws, map[string]any{"url": box.URL, "apiKey": capiboxtest.Key})
	if err != nil {
		t.Fatal(err)
	}
	c := &domain.Credential{WorkspaceID: ws, Name: name, Type: engine.CapiboxConnection, Data: data}
	if err := st.CreateCredential(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

// boxes is an engine with the steps, and a store.
func boxes(t *testing.T) (*engine.Engine, *store.Store, *crypto.Vault) {
	t.Helper()
	t.Cleanup(netguard.Swap(netguard.Config{Allow: []string{"127.0.0.0/8"}}))
	st, err := store.Open("sqlite", "file:"+t.TempDir()+"/t.db?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	vault := crypto.TestVault()
	reg := nodes.NewRegistry()
	reg.Register(core.All()...)
	reg.Register(native.All()...)
	eng := engine.New(reg, script.New(time.Second), st, eventbus.New(), vault, nil, engine.Options{Workers: 2, Runtimes: script.RuntimeMap(script.BuiltinRuntimes())}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); eng.Stop() })
	eng.Start(ctx)
	return eng, st, vault
}

// The capibox of a workspace is the one of the connection that is named, or
// the only one it has.
func TestWhichCapiboxAWorkspaceHas(t *testing.T) {
	ctx := context.Background()
	eng, st, vault := boxes(t)
	one, two := capiboxtest.New(t), capiboxtest.New(t)
	at := func(ws, ref string) string {
		c, err := eng.Capibox(ctx, ws, ref)
		if err != nil {
			return err.Error()
		}
		return c.URL()
	}
	if got := at("w", ""); !strings.HasPrefix(got, "this workspace has no connection to a capibox") {
		t.Errorf("none: %s", got)
	}
	id := connect(t, st, vault, "w", "Office", one)
	connect(t, st, vault, "other", "Elsewhere", two)
	for _, ref := range []string{"", "Office", " office ", id} {
		if got := at("w", ref); got != one.URL {
			t.Errorf("%q: %s", ref, got)
		}
	}
	if got := at("w", "Elsewhere"); !strings.Contains(got, `called "Elsewhere" (it has: Office)`) {
		t.Errorf("one of another workspace: %s", got)
	}
	connect(t, st, vault, "w", "Home", two)
	if got := at("w", ""); !strings.Contains(got, "several connections to a capibox (Home, Office): choose one") && !strings.Contains(got, "several connections to a capibox (Office, Home): choose one") {
		t.Errorf("two: %s", got)
	}
	if got := at("w", "home"); got != two.URL {
		t.Errorf("the second: %s", got)
	}
}

// A connection of a workspace reaches no private address, unless it is the
// capibox that the administrator linked the server to.
func TestTheCapiboxOfTheServerIsReachedWhereverItIs(t *testing.T) {
	eng, _, _ := boxes(t)
	defer netguard.Swap(netguard.Config{})()
	srv := capiboxtest.New(t)
	ask := func(url string) error {
		c, err := eng.OpenCapibox(map[string]any{"url": url, "apiKey": capiboxtest.Key})
		if err == nil {
			_, err = c.Check(context.Background())
		}
		return err
	}
	if err := ask(srv.URL); err == nil {
		t.Error("a workspace reached an address of the server's own network")
	}
	if c, err := eng.ServerCapibox(); c != nil || err != nil {
		t.Errorf("linked to none: %v %v", c, err)
	}
	link, ok := capibox.Link{URL: srv.URL, Key: capiboxtest.Key}, true
	eng.SetServerCapibox(func() (capibox.Link, bool) { return link, ok })
	if err := ask(srv.URL + "/"); err != nil {
		t.Errorf("the capibox of the server: %v", err)
	}
	c, err := eng.ServerCapibox()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Check(context.Background()); err != nil {
		t.Errorf("asked by the server: %v", err)
	}
	if ok = false; ask(srv.URL) == nil {
		t.Error("it is still reached after the link was taken away")
	}
	if c, err := eng.ServerCapibox(); c != nil || err != nil {
		t.Errorf("after it was taken away: %v %v", c, err)
	}
}

// Code in another language runs in the capibox of the step's connection, in
// the only one of the workspace, or in the one of the server.
func TestWhereCodeRuns(t *testing.T) {
	ctx := context.Background()
	eng, st, vault := boxes(t)
	answer := func(name string) *capiboxtest.Server {
		s := capiboxtest.New(t)
		s.Answer("POST /run", `{"stream":"stdout","text":"{\"result\":[{\"json\":{\"at\":\"`+name+`\"}}]}"}`+"\n"+`{"exitCode":0}`)
		return s
	}
	server, office, home := answer("server"), answer("office"), answer("home")
	linked := false
	eng.SetServerCapibox(func() (capibox.Link, bool) { return server.Link(), linked })
	where := func(ws, connection string) string {
		g := domain.Graph{Nodes: []domain.Node{{ID: "t", Type: "trigger.manual", Name: "Start"},
			{ID: "c", Type: "core.code", Name: "Count", Credential: connection, Params: map[string]any{"language": "python", "code": "return []"}}},
			Edges: []domain.Edge{{ID: "1", Source: "t", SourcePort: "main", Target: "c", TargetPort: "main"}}}
		ex := &domain.Execution{WorkspaceID: ws, WorkflowID: "wf", Mode: domain.ModeManual, Graph: g}
		if err := eng.Submit(ctx, ex); err != nil {
			t.Fatal(err)
		}
		res, err := eng.Wait(ctx, "", ex.ID)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != domain.StatusSuccess {
			return res.Error
		}
		for _, r := range res.NodeRuns {
			if r.NodeID == "c" && len(r.Output["main"]) == 1 {
				at, _ := r.Output["main"][0]["at"].(string)
				return at
			}
		}
		return "nothing"
	}
	if got := where("w", ""); !strings.Contains(got, "nowhere to run one: link this server to a capibox") {
		t.Errorf("nowhere: %s", got)
	}
	linked = true
	if got := where("w", ""); got != "server" {
		t.Errorf("a workspace without one: %s", got)
	}
	id := connect(t, st, vault, "w", "Office", office)
	if got := where("w", ""); got != "office" {
		t.Errorf("a workspace with one: %s", got)
	}
	connect(t, st, vault, "w", "Home", home)
	if got := where("w", ""); got != "server" {
		t.Errorf("a workspace with two, of which none is chosen: %s", got)
	}
	if got := where("w", id); got != "office" {
		t.Errorf("one that is chosen: %s", got)
	}
	linked = false
	if got := where("w", ""); !strings.Contains(got, "choose one") {
		t.Errorf("two and no other place: %s", got)
	}
}
