package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/llm"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/nodes/native"
	"github.com/capikit/capiflow/internal/userdata"
)

func parts(t *testing.T, p ...llm.Part) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func call(id, name string, in any) llm.Part {
	b, _ := json.Marshal(in)
	return llm.Part{Type: "tool_call", ID: id, Name: name, Input: b}
}

func TestLinkSet(t *testing.T) {
	var l linkSet
	if l.add("table", "  ", "steps", "") != nil || l.add("table", "{{ $json.t }}", "steps", "") != nil {
		t.Fatal("empty names and expressions are not resources")
	}
	a := l.add("table", "Orders", "steps", "Save")
	b := l.add("table", "orders", "assistant", "")
	l.add("table", "orders", "steps", "Save")
	l.add("table", "orders", "steps", "Read")
	if a != b || len(l.order) != 1 || strings.Join(a.Via, ",") != "steps,assistant" || strings.Join(a.Steps, ",") != "Save,Read" {
		t.Fatalf("%+v", a)
	}
}

func TestStepAndAppLinks(t *testing.T) {
	reg := nodes.NewRegistry()
	reg.Register(native.All()...)
	wf := domain.Workflow{ID: "wf1", Name: "Daily report", Graph: domain.Graph{Nodes: []domain.Node{
		{Name: "Save", Type: "table.insert", Params: map[string]any{"table": "orders"}},
		{Name: "Chosen as it runs", Type: "table.query", Params: map[string]any{"table": "{{ $json.table }}"}},
		{Name: "Unknown", Type: "no.such.type", Params: map[string]any{"table": "x"}},
	}}}
	var l linkSet
	stepLinks(&l, wf, reg)
	if len(l.order) != 1 || l.order[0].Kind != "table" || l.order[0].Name != "orders" || strings.Join(l.order[0].Steps, ",") != "Save" {
		t.Fatalf("%+v", l.order)
	}

	page := func(ref string) domain.AppPage {
		return domain.AppPage{Sections: []domain.AppSection{{Blocks: []domain.AppBlock{{Type: "button", Props: map[string]any{"workflow": ref}}}}}}
	}
	apps := []domain.App{
		{ID: "a1", Name: "Sales", Pages: []domain.AppPage{page("wf1")}},
		{ID: "a2", Name: "Panel", Pages: []domain.AppPage{page("daily REPORT")}},
		{ID: "a3", Name: "Other", Pages: []domain.AppPage{page("wf2")}},
	}
	appLinks(&l, wf, apps)
	var names []string
	for _, it := range l.order {
		if it.Kind == "app" {
			names = append(names, it.Name+"="+it.ID)
		}
	}
	if strings.Join(names, " ") != "Sales=a1 Panel=a2" {
		t.Fatalf("%v", names)
	}
}

func TestAssistantLinks(t *testing.T) {
	msgs := []domain.Message{
		{Role: "user", Parts: parts(t, llm.Part{Type: "text", Text: "make it"})},
		{Role: "assistant", Parts: parts(t,
			call("c1", "create_table", map[string]any{"name": "quotes"}),
			call("c2", "save_app", map[string]any{"app": map[string]any{"name": "Quotes board"}}),
			call("c4", "create_table", map[string]any{"name": "failed_one"}),
			call("c7", "run_workflow", map[string]any{}),
			llm.Part{Type: "tool_call", ID: "c8", Name: "create_table", Input: json.RawMessage(`[1]`)},
		)},
		{Role: "user", Parts: parts(t, llm.Part{Type: "tool_result", ID: "c4", IsError: true}, llm.Part{Type: "tool_result", ID: "c1"})},
		{Role: "assistant", Parts: json.RawMessage(`not json`)},
	}
	var l linkSet
	assistantLinks(&l, msgs)
	var got []string
	for _, it := range l.order {
		got = append(got, it.Kind+":"+it.Name+":"+strings.Join(it.Via, ","))
	}
	if strings.Join(got, " ") != "table:quotes:assistant app:Quotes board:assistant" {
		t.Fatalf("%v", got)
	}
}

// The route end to end: what the steps, an app and the assistant tie to the
// workflow, with what exists now, through capiflow.
func TestWorkflowResourcesCLI(t *testing.T) {
	f := ctlServer(t)
	ctx := context.Background()
	if _, err := f.api.UserData.CreateTable(ctx, f.ws, "orders", []userdata.Column{{Name: "total", Type: "number"}}); err != nil {
		t.Fatal(err)
	}
	wf := &domain.Workflow{WorkspaceID: f.ws, Name: "Daily report", CreatedBy: f.admin.ID, Graph: domain.Graph{Nodes: []domain.Node{
		{ID: "a", Name: "Save", Type: "table.insert", Params: map[string]any{"table": "orders"}},
		{ID: "b", Name: "Read", Type: "table.query", Params: map[string]any{"table": "ghost"}},
	}}}
	if err := f.st.CreateWorkflow(ctx, wf); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.SaveApp(ctx, domain.App{WorkspaceID: f.ws, Name: "Sales", Slug: "sales", Access: "internal",
		Pages: []domain.AppPage{{Title: "Home", Sections: []domain.AppSection{{Blocks: []domain.AppBlock{
			{ID: "btn", Type: "button", W: 3, H: 1, Props: map[string]any{"workflow": wf.ID}}}}}}}}); err != nil {
		t.Fatal(err)
	}
	conv, err := f.st.ConversationForWorkflow(ctx, *wf, f.admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.st.AddMessage(ctx, &domain.Message{ConversationID: conv.ID, Role: "assistant",
		Parts: parts(t, call("c1", "create_table", map[string]any{"name": "orders"}))}); err != nil {
		t.Fatal(err)
	}

	out := ctlOK(t, "workflow", "resources", "Daily report")
	for _, want := range []string{"orders", "0 rows", "steps, assistant: Save", "ghost", "MISSING", "Sales", "app"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	var res map[string][]linked
	if err := json.Unmarshal([]byte(ctlOK(t, "workflow", "resources", "Daily report", "-o", "json")), &res); err != nil {
		t.Fatal(err)
	}
	if len(res["tables"]) != 2 || res["tables"][0].Name != "ghost" || res["tables"][0].Exists || !res["tables"][1].Exists ||
		len(res["apps"]) != 1 || res["apps"][0].ID == "" || len(res) != 2 {
		t.Fatalf("%+v", res)
	}
	ctlFails(t, "no workflow named", "workflow", "resources", "Nope")
}
