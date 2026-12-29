package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/userdata"
)

// Autonomous tests what it builds without asking, but a person allows a run
// that takes away what cannot be put back.
func TestAutoModeAsksBeforeARunThatLoses(t *testing.T) {
	step := func(typ string, params map[string]any) domain.Node {
		return domain.Node{ID: "s", Name: "Step", Type: typ, Params: params}
	}
	for _, c := range []struct {
		step domain.Node
		risk nodes.Risk
	}{
		{step("docker.volume", map[string]any{"operation": "list"}), nodes.RiskRead},
		{step("docker.volume", map[string]any{"operation": "ensure", "name": "photos"}), nodes.RiskWrite},
		{step("docker.volume", map[string]any{"operation": "remove", "name": "photos"}), nodes.RiskDestructive},
		{step("capibox.action", map[string]any{"kind": "container", "name": "api", "action": "events"}), nodes.RiskRead},
		{step("capibox.action", map[string]any{"kind": "container", "name": "api", "action": "restart"}), nodes.RiskWrite},
		{step("capibox.action", map[string]any{"kind": "volume", "name": "photos", "action": "remove", "args": map[string]any{"path": "2025"}}), nodes.RiskDestructive},
		{step("capibox.run", map[string]any{"image": "alpine:3"}), nodes.RiskDestructive},
	} {
		if risk, _ := riskOf(stepTypes(), domain.Graph{Nodes: []domain.Node{c.step}}); risk != c.risk {
			t.Errorf("%s %v: %s, want %s", c.step.Type, c.step.Params, risk, c.risk)
		}
	}

	// Each run ends at the step, as the workspace has no capibox.
	e := newWorkEnv(t)
	r, a := e.run(domain.AgentAuto)
	r.did = &turnWork{}
	runs := func(action string, in map[string]any, ans Answer) (any, error, map[string]any) {
		t.Helper()
		wf, err := e.st.Workflow(context.Background(), e.ws, e.wf)
		if err != nil {
			t.Fatal(err)
		}
		remove := step("capibox.action", map[string]any{"kind": "volume", "name": "photos", "action": action})
		g := domain.Graph{Nodes: []domain.Node{{ID: "start", Name: "Start", Type: "trigger.manual"}, remove},
			Edges: []domain.Edge{{ID: "e", Source: "start", SourcePort: "main", Target: "s", TargetPort: "main"}}}
		if _, err := e.st.SaveWorkflowGraph(context.Background(), wf.ID, wf.Revision, g); err != nil {
			t.Fatal(err)
		}
		return answered(t, a, e.wf, ans, func() (any, error) { return r.runWorkflow(in) })
	}
	_, err, asked := runs("remove", map[string]any{}, Answer{Message: "keep them"})
	if asked == nil || err == nil || !strings.Contains(err.Error(), "keep them") || !r.did.refusedTest() {
		t.Fatalf("a no: asked %v, err %v", asked, err)
	}
	if asked["risk"] != nodes.RiskDestructive || !strings.Contains(fmt.Sprint(asked["nodes"]), "Step (Act on the capibox: destructive)") {
		t.Errorf("the question: %v", asked)
	}
	if out, err, asked := runs("remove", map[string]any{}, Answer{Approved: true}); err != nil || asked == nil || !strings.Contains(fmt.Sprint(out), "no connection to a capibox") {
		t.Errorf("a yes: asked %v, err %v, %v", asked, err, out)
	}
	if _, err, asked := runs("remove", map[string]any{"check": true}, Answer{}); err != nil || asked != nil {
		t.Errorf("a check changes nothing: asked %v, err %v", asked, err)
	}
	if _, err, asked := runs("files", map[string]any{}, Answer{}); err != nil || asked != nil {
		t.Errorf("one that only reads: asked %v, err %v", asked, err)
	}
}

// editsTable is a run over a table with two rows, in a mode.
func editsTable(t *testing.T, mode domain.AgentMode) (workEnv, *run, *Agent, *userdata.Store) {
	t.Helper()
	e := newWorkEnv(t)
	r, a := e.run(mode)
	a.data = userdata.New(t.TempDir())
	t.Cleanup(func() { a.data.Close() })
	ctx := context.Background()
	if _, err := a.data.CreateTableAt(ctx, e.ws, "quotes", []userdata.Column{{Name: "name", Type: "text"}, {Name: "fone", Type: "text"}},
		userdata.Place{ProjectID: e.proj}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.data.Insert(ctx, e.ws, "quotes", []map[string]any{{"name": "Ana Lima", "fone": "555-0100"}, {"name": "Bruno Reis", "fone": "555-0101"}}); err != nil {
		t.Fatal(err)
	}
	return e, r, a, a.data
}

func columnsOf(t *testing.T, st *userdata.Store, ws string) []string {
	t.Helper()
	tb, err := st.GetTable(context.Background(), ws, "quotes")
	if err != nil {
		t.Fatal(err)
	}
	return names(tb.Columns)
}

func TestEditTable(t *testing.T) {
	e, r, a, st := editsTable(t, domain.AgentAuto)
	_, err, asked := answered(t, a, e.wf, Answer{}, func() (any, error) {
		return r.editTable(map[string]any{"table": "quotes", "add": []any{map[string]any{"name": "city", "type": "text"}},
			"rename": []any{map[string]any{"from": "fone", "to": "phone"}}})
	})
	if err != nil || asked != nil {
		t.Fatalf("adding and renaming: asked %v, err %v", asked, err)
	}
	if got := columnsOf(t, st, e.ws); !slices.Equal(got, []string{"name", "phone", "city"}) {
		t.Fatalf("columns %v", got)
	}

	del := func() (any, error) {
		return r.editTable(map[string]any{"table": "quotes", "delete": []any{"phone"}})
	}
	_, err, asked = answered(t, a, e.wf, Answer{}, del)
	if asked == nil || err == nil || !slices.Contains(columnsOf(t, st, e.ws), "phone") {
		t.Fatalf("a no: asked %v, err %v, columns %v", asked, err, columnsOf(t, st, e.ws))
	}
	if asked["table"] != "quotes" || asked["rows"] != int64(2) {
		t.Fatalf("the question: %v", asked)
	}
	if _, err, _ = answered(t, a, e.wf, Answer{Approved: true}, del); err != nil || slices.Contains(columnsOf(t, st, e.ws), "phone") {
		t.Fatalf("a yes: %v, columns %v", err, columnsOf(t, st, e.ws))
	}
	if evs, _ := e.st.ListAudit(context.Background(), domain.AuditQuery{WorkspaceID: e.ws, ActionPrefix: "table."}); len(evs) != 2 || evs[0].Action != "table.alter" || evs[0].Actor != domain.ActorAgent {
		t.Fatalf("the activity: %+v", evs)
	}
}

// What the same turn made holds only what its tests put there: a column that
// turned out not to be good goes without a question. The next turn asks.
func TestEditTableOfTheSameTurn(t *testing.T) {
	e, r, a, st := editsTable(t, domain.AgentAuto)
	r.did = &turnWork{}
	column := func(name string) map[string]any { return map[string]any{"name": name, "type": "text"} }
	if _, err := r.createTable(map[string]any{"name": "news", "columns": []any{column("title"), column("summary"), column("link")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Insert(context.Background(), e.ws, "news", []map[string]any{{"title": "A launch", "summary": "<img>", "link": "a"}}); err != nil {
		t.Fatal(err)
	}
	r.did.madeTable("news", 1) // as after a test
	del := func(r *run, table, column string) map[string]any {
		_, err, asked := answered(t, a, e.wf, Answer{Approved: true}, func() (any, error) {
			return r.editTable(map[string]any{"table": table, "delete": []any{column}})
		})
		if err != nil {
			t.Fatal(err)
		}
		return asked
	}
	if asked := del(r, "news", "summary"); asked != nil {
		t.Errorf("asked about a table it had just made: %v", asked)
	}
	if asked := del(r, "quotes", "fone"); asked == nil {
		t.Error("a table that was there before went without a question")
	}
	next, _ := e.run(domain.AgentAuto)
	next.a, next.did = a, &turnWork{}
	if asked := del(next, "news", "link"); asked == nil {
		t.Error("the next turn deleted a column without a question")
	}
}

// The assistant takes out the rows its own tests left in a table it has just
// made, and no others: not those of a table that was there, nor what somebody
// added meanwhile, nor those the next turn finds, nor what a workflow that is
// on by now may have stored.
func TestATableOfTheSameTurnIsEmptied(t *testing.T) {
	e, r, a, st := editsTable(t, domain.AgentAuto)
	r.did = &turnWork{}
	ctx := context.Background()
	if _, err := r.createTable(map[string]any{"name": "orders", "columns": []any{map[string]any{"name": "item", "type": "text"}}}); err != nil {
		t.Fatal(err)
	}
	fill := func() {
		t.Helper()
		if _, err := st.Insert(ctx, e.ws, "orders", []map[string]any{{"item": "a test"}, {"item": "another"}}); err != nil {
			t.Fatal(err)
		}
		r.did.madeTable("orders", 2) // as after a test
	}
	rows := func(table string) int64 {
		t.Helper()
		tb, err := st.GetTable(ctx, e.ws, table)
		if err != nil {
			t.Fatal(err)
		}
		return tb.Rows
	}
	fill()
	out, err := r.editTable(map[string]any{"table": "orders", "empty": true})
	if err != nil || out.(map[string]any)["rowsTakenOut"] != int64(2) || rows("orders") != 0 {
		t.Fatalf("emptied: %v %v, %d rows left", out, err, rows("orders"))
	}
	evs, _ := e.st.ListAudit(ctx, domain.AuditQuery{WorkspaceID: e.ws, ActionPrefix: "table.rows."})
	if len(evs) != 1 || evs[0].Actor != domain.ActorAgent || evs[0].TargetName != "orders" || fmt.Sprint(evs[0].Details["rows"]) != "2" {
		t.Errorf("the activity: %+v", evs)
	}

	refused := func(who string, r *run, table string) {
		t.Helper()
		before := rows(table)
		if _, err := r.editTable(map[string]any{"table": table, "empty": true}); err == nil || !strings.Contains(err.Error(), "rows of the person's") || rows(table) != before {
			t.Errorf("%s: %v, %d of %d rows left", who, err, rows(table), before)
		}
	}
	refused("a table that was there before", r, "quotes")
	fill()
	if _, err := st.Insert(ctx, e.ws, "orders", []map[string]any{{"item": "what somebody sent"}}); err != nil {
		t.Fatal(err)
	}
	refused("a row no test put there", r, "orders")
	r.did.madeTable("orders", 3)
	next, _ := e.run(domain.AgentAuto)
	next.a, next.did = a, &turnWork{}
	refused("the next turn", next, "orders")
	wf, err := e.st.Workflow(ctx, e.ws, e.wf)
	if err != nil {
		t.Fatal(err)
	}
	r.did.changing(wf)
	if err := e.st.SetWorkflowActive(ctx, e.wf, true); err != nil {
		t.Fatal(err)
	}
	refused("a workflow that is on", r, "orders")
}

func TestEditTableRefuses(t *testing.T) {
	e, r, _, st := editsTable(t, domain.AgentAuto)
	for _, c := range []struct {
		in   map[string]any
		says string
	}{
		{map[string]any{"table": "orders"}, "no table"},
		{map[string]any{"table": "quotes"}, "say what to change"},
		{map[string]any{"table": "quotes", "rename": []any{"phone"}}, "say what to change"},
		{map[string]any{"table": "quotes", "add": "city"}, "column"},
		{map[string]any{"table": "quotes", "delete": []any{"id"}}, "no column"},
		{map[string]any{"table": "quotes", "delete": []any{"email"}}, "it has name, fone"},
	} {
		if _, err := r.editTable(c.in); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%v: %v", c.in, err)
		}
	}
	if got := columnsOf(t, st, e.ws); !slices.Equal(got, []string{"name", "fone"}) {
		t.Fatalf("columns %v", got)
	}

	// Another project's table with rows is not this work's to change.
	other := &domain.Project{WorkspaceID: e.ws, Name: "Office"}
	if err := e.st.CreateProject(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MoveTable(context.Background(), e.ws, "quotes", userdata.Place{ProjectID: other.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.editTable(map[string]any{"table": "quotes", "add": []any{map[string]any{"name": "city", "type": "text"}}}); err == nil || !strings.Contains(err.Error(), "belongs to other work") {
		t.Fatalf("a table of other work: %v", err)
	}

	rp, _ := e.run(domain.AgentPlan)
	if _, err := rp.editTable(map[string]any{"table": "quotes"}); err == nil || !strings.Contains(err.Error(), "plan mode") {
		t.Fatalf("plan mode: %v", err)
	}
}
