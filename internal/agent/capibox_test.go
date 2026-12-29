package agent_test

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/llm"
	"github.com/capikit/capiflow/internal/nodes/native"
)

// withCapibox has the steps that ask a capibox, and one that answers.
func withCapibox(t *testing.T) (*fixture, *capiboxtest.Server) {
	t.Helper()
	f, box := setup(t), capiboxtest.New(t)
	f.eng.Registry().Register(native.All()...)
	f.eng.Registry().RegisterCredential(native.Credentials()...)
	// It is on this machine, where only the address of the server's own is reached.
	f.eng.SetServerCapibox(func() (capibox.Link, bool) { return box.Link(), true })
	return f, box
}

// connect makes a connection to the capibox, as a person does; it returns its id.
func (f *fixture) connect(t *testing.T, name string, box *capiboxtest.Server) string {
	t.Helper()
	ctx := context.Background()
	data, err := f.vault.EncryptJSON(ctx, f.ws.ID, map[string]any{"url": box.URL, "apiKey": capiboxtest.Key})
	if err != nil {
		t.Fatal(err)
	}
	c := &domain.Credential{WorkspaceID: f.ws.ID, Name: name, Type: engine.CapiboxConnection, Data: data, CreatedBy: f.u.ID}
	if err := f.st.CreateCredential(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func TestListCapibox(t *testing.T) {
	f, box := withCapibox(t)
	ask := func(id string, in map[string]any) llm.Part { return call(id, "list_capibox", in) }
	told := converse(t, f, &scripted{turns: []llm.Message{calls(ask("kind", map[string]any{"kind": "secret"}), ask("none", map[string]any{"kind": "job"}))}}, "Run the report")
	if got := told["kind"]; !strings.Contains(got, "say which kind: container, job, build, volume, registry, domain, addresses") {
		t.Errorf("another kind: %s", got)
	}
	if got := told["none"]; !strings.Contains(got, "no connection to a capibox") || !strings.Contains(got, "request_credential (type capibox)") {
		t.Errorf("without a connection it says what the person does: %s", got)
	}

	f.connect(t, "Office", box)
	box.Answer("GET /infra/job", []map[string]any{
		{"kind": "job", "name": "weekly-report", "image": "local/report", "status": map[string]any{"state": "ready", "summary": "last run: success"}},
		{"kind": "job", "name": "clean-up", "status": map[string]any{"state": "failed", "summary": "last run: error", "reason": "Failed", "message": "it ended with code 2"}},
		{"kind": "job", "name": "new"}})
	box.Answer("GET /infra/domain", []any{})
	box.Answer("GET /infra/registry", []map[string]any{{"kind": "registry", "name": "ghcr"}})
	box.Answer("GET /infra/volume", capiboxtest.Refusal{Status: 403, Code: "forbidden", Message: "only a member can do this"})
	told = converse(t, f, &scripted{turns: []llm.Message{calls(ask("jobs", map[string]any{"kind": "Job"}), ask("named", map[string]any{"kind": "job", "connection": "office"}),
		ask("other", map[string]any{"kind": "job", "connection": "Home"}), ask("empty", map[string]any{"kind": "domain"}), ask("logins", map[string]any{"kind": "registry"}), ask("refused", map[string]any{"kind": "volume"}))}}, "Now it is there")
	var got, want any
	_ = json.Unmarshal([]byte(told["jobs"]), &got)
	_ = json.Unmarshal([]byte(`{"jobs":[{"name":"weekly-report","state":"ready","summary":"last run: success"},
		{"name":"clean-up","state":"failed","summary":"last run: error","reason":"Failed","message":"it ended with code 2"},{"name":"new"}]}`), &want)
	if !reflect.DeepEqual(got, want) || told["named"] != told["jobs"] {
		t.Errorf("the jobs: %s\nby the name of the connection: %s", told["jobs"], told["named"])
	}
	for id, says := range map[string]string{"other": `no connection to a capibox called "Home" (it has: Office)`, "empty": `{"domains":[]}`, "logins": `{"registries":[{"name":"ghcr"}]}`, "refused": "may not do this: only a member can do this"} {
		if !strings.Contains(told[id], says) {
			t.Errorf("%s: %s", id, told[id])
		}
	}
	for _, what := range box.Names() {
		if !strings.HasPrefix(what, "GET ") {
			t.Errorf("it only reads, and asked %s", what)
		}
	}
}

// A step that works in a capibox needs no connection of its own while the
// workspace has one: what is missing is said when there is none, or several.
func TestAStepWithoutItsCapibox(t *testing.T) {
	f, box := withCapibox(t)
	told := converse(t, f, &scripted{turns: []llm.Message{calls(patch("none",
		map[string]any{"op": "add_node", "id": "start", "type": "trigger.manual", "name": "Start"},
		map[string]any{"op": "add_node", "id": "code", "type": "git.fetch", "name": "Get the site", "params": map[string]any{"repository": "https://git.example.com/ana/site", "volume": "site-src"}},
		map[string]any{"op": "add_node", "id": "report", "type": "capibox.job", "name": "Run the report", "params": map[string]any{"job": "weekly-report"}},
		map[string]any{"op": "connect", "source": "start", "target": "code"},
		map[string]any{"op": "connect", "source": "code", "target": "report"}))}}, "Run the report")
	for _, step := range []string{"Get the site", "Run the report"} {
		if want := `\"` + step + `\" needs a connection (capibox) and there is none here: ask for it once, with request_credential`; !strings.Contains(told["none"], want) {
			t.Errorf("%s: %s", step, told["none"])
		}
	}

	read := func() string {
		t.Helper()
		return converse(t, f, &scripted{turns: []llm.Message{calls(call("read", "get_workflow", map[string]any{}))}}, "Look at it")["read"]
	}
	office := f.connect(t, "Office", box)
	if got := read(); !strings.Contains(got, "weekly-report") || strings.Contains(got, "withoutCredential") {
		t.Errorf("the only one there is is taken: %s", got)
	}
	f.connect(t, "Home", box)
	got := read()
	if !strings.Contains(got, `\"Run the report\" needs a connection: put the id of the right one in its \"credential\" (`) || !strings.Contains(got, `\"Office\", id `+office) ||
		!strings.Contains(got, `\"Get the site\" does not say which capibox: put the name of its connection in the setting capibox (`) {
		t.Errorf("one of two: %s", got)
	}
	converse(t, f, &scripted{turns: []llm.Message{calls(patch("said", map[string]any{"op": "update_node", "id": "code", "params": map[string]any{"capibox": "Office"}},
		map[string]any{"op": "update_node", "id": "report", "credential": office}))}}, "The office's")
	if got := read(); strings.Contains(got, "withoutCredential") {
		t.Errorf("both say which: %s", got)
	}
}

// A workflow may come with steps that capiflow does not have: the assistant is
// told of each, with what does the same here.
func TestStepsOfATypeThatIsNotHere(t *testing.T) {
	f, _ := withCapibox(t)
	ctx := context.Background()
	wf, err := f.st.Workflow(ctx, f.ws.ID, f.wf.ID)
	if err != nil {
		t.Fatal(err)
	}
	g := domain.Graph{Nodes: []domain.Node{{ID: "start", Name: "Start", Type: "trigger.manual"}, {ID: "job", Name: "Report", Type: "job.run", Params: map[string]any{"job": "report"}},
		{ID: "box", Name: "Site", Type: "infra.container"}, {ID: "odd", Name: "Odd", Type: "table.nothing", Disabled: true}},
		Edges: []domain.Edge{{ID: "e", Source: "start", SourcePort: "main", Target: "job", TargetPort: "main"}}}
	if _, err := f.st.SaveWorkflowGraph(ctx, wf.ID, wf.Revision, g); err != nil {
		t.Fatal(err)
	}
	model := &scripted{turns: []llm.Message{
		calls(call("read", "get_workflow", map[string]any{})),
		calls(patch("again", map[string]any{"op": "add_node", "type": "image.build", "name": "Build it"})),
		calls(patch("mend", map[string]any{"op": "update_node", "id": "job", "type": "capibox.job"})),
		say("Done."),
	}}
	told := converse(t, f, model, "Why does it not run?")
	for _, want := range []string{`\"Report\" cannot run: capiflow has no step type job.run: use capibox.job in its place"`, `\"Site\" cannot run: capiflow has no step type infra.container: what it declared belongs to a capibox.`,
		`\"Odd\" cannot run: unknown node type \"table.nothing\"; there is: `} {
		if !strings.Contains(told["read"], want) {
			t.Errorf("the workflow does not say %s\n%s", want, told["read"])
		}
	}
	if got := told["again"]; !strings.Contains(got, "nothing was changed") || !strings.Contains(got, "use capibox.build in its place") {
		t.Errorf("a new one of such a type: %s", got)
	}
	if got := told["mend"]; strings.Contains(got, "job.run") || !strings.Contains(got, `"Site\" cannot run`) {
		t.Errorf("one was replaced: %s", got)
	}
	if look := lastText(model.seen[len(model.seen)-1]); !strings.Contains(look, `- "Site" cannot run: `) {
		t.Errorf("the look at the end does not say what cannot run:\n%s", look)
	}
}
