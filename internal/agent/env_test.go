package agent

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/eventbus"
	"github.com/capikit/capiflow/internal/script"
	"github.com/capikit/capiflow/internal/store"
)

// workEnv is a workspace with a user and a workflow in a project.
type workEnv struct {
	st   *store.Store
	bus  *eventbus.Bus
	eng  *engine.Engine
	user domain.User
	ws   string
	proj string
	wf   string
}

func newWorkEnv(t *testing.T) workEnv {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db")+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	u := &domain.User{Email: "a@example.test", Name: "A", PasswordHash: "x"}
	ws, err := st.Bootstrap(ctx, u, "W")
	if err != nil {
		t.Fatal(err)
	}
	p := &domain.Project{WorkspaceID: ws.ID, Name: "Shop"}
	if err := st.CreateProject(ctx, p); err != nil {
		t.Fatal(err)
	}
	wf := &domain.Workflow{WorkspaceID: ws.ID, ProjectID: p.ID, Name: "Orders"}
	if err := st.CreateWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	bus := eventbus.New()
	eng := engine.New(stepTypes(), script.New(time.Second), st, bus, crypto.TestVault(), nil, engine.Options{Workers: 1}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	running, stop := context.WithCancel(ctx)
	t.Cleanup(func() { stop(); eng.Stop() })
	eng.Start(running)
	return workEnv{st: st, bus: bus, eng: eng, user: *u, ws: ws.ID, proj: p.ID, wf: wf.ID}
}

// run makes a run of the workflow's assistant in a mode.
func (e workEnv) run(mode domain.AgentMode) (*run, *Agent) {
	a := &Agent{store: e.st, eng: e.eng, bus: e.bus, asks: map[string]*interaction{}}
	return &run{a: a, ctx: context.Background(), wsID: e.ws, wfID: e.wf, user: e.user, opts: Options{Mode: mode}}, a
}

// answered runs a tool, answers the question it asks with ans and returns
// the tool's result and the question (nil when none was asked).
func answered(t *testing.T, a *Agent, wf string, ans Answer, tool func() (any, error)) (any, error, map[string]any) {
	t.Helper()
	type res struct {
		out any
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := tool()
		done <- res{out, err}
	}()
	var asked map[string]any
	deadline := time.After(20 * time.Second)
	for {
		select {
		case r := <-done:
			return r.out, r.err, asked
		case <-deadline:
			t.Fatal("the tool neither asked nor finished")
		case <-time.After(2 * time.Millisecond):
		}
		if asked != nil {
			continue
		}
		if p := a.Pending(wf); len(p) > 0 {
			asked = p[0]
			if err := a.Resolve(a.asks[asked["id"].(string)].workspaceID, asked["id"].(string), ans); err != nil {
				t.Fatal(err)
			}
		}
	}
}
