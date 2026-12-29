package ctl

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
)

// workshop is a server where the assistant has built what the test says, and
// that does what the test says when it is used.
type workshop struct {
	mu     sync.Mutex
	flows  []domain.Workflow // the first is the one of the conversation
	apps   []domain.App
	tables map[string][]map[string]any
	runs   []execution // the newest first
	waits  map[string][]wait
	did    []string // what was asked besides reading
	// The answers to what is not read: a request of a visitor, an answer to a
	// wait, a run. They get what was sent.
	visit   func(path string, body map[string]any) (int, string)
	decide  func(id string, body map[string]any) (int, string)
	run     func(body map[string]any) (int, string)
	block   func(id string) (int, string)
	pending []map[string]any // what the assistant asks before it ends
	refuse  string           // "METHOD PATH" that is refused
}

// begin starts a run, and gives its id.
func (w *workshop) begin(status domain.ExecStatus, steps ...domain.NodeRun) string {
	id := fmt.Sprintf("run-%d", len(w.runs)+1)
	w.runs = append([]execution{{ID: id, Status: status, NodeRuns: steps}}, w.runs...)
	return id
}

// end ends a run.
func (w *workshop) end(id string, status domain.ExecStatus) {
	delete(w.waits, id)
	for i := range w.runs {
		if w.runs[i].ID == id {
			w.runs[i].Status = status
		}
	}
}

func (w *workshop) handle(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()
	body := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&body)
	_, _ = io.Copy(io.Discard, r.Body)
	out := func(v any) { _ = json.NewEncoder(rw).Encode(v) }
	raw := func(status int, text string) {
		rw.WriteHeader(status)
		_, _ = io.WriteString(rw, text)
	}
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/v1"), "/workspaces/"+testWorkspace)
	what := r.Method + " " + path
	if r.Method != "GET" {
		w.did = append(w.did, what)
	}
	if w.refuse != "" && strings.HasPrefix(what, w.refuse) {
		raw(500, `{"error":{"message":"broken"}}`)
		return
	}
	last := path[strings.LastIndex(path, "/")+1:]
	switch {
	case !strings.HasPrefix(r.URL.Path, "/api/v1") || strings.HasSuffix(path, "/submit") || strings.HasPrefix(path, "/forms/") && r.Method == "POST":
		if r.URL.RawQuery != "" && r.Method != "POST" {
			for k := range r.URL.Query() {
				body[k] = r.URL.Query().Get(k)
			}
		}
		if values, ok := body["values"].(map[string]any); ok {
			body = values
		}
		if strings.HasPrefix(r.URL.Path, "/webhook-test/") && r.Header.Get("Authorization") != "" {
			raw(400, "the key of the person came with it")
			return
		}
		status, text := w.visit(path, body)
		raw(status, text)
	case what == "GET /forms/scenario-wf1":
		out(map[string]any{"form": map[string]any{"fields": w.flows[0].Graph.Nodes[0].Params["fields"]}})
	case what == "POST /projects":
		out(map[string]any{"id": "p1"})
	case what == "POST /workflows":
		out(map[string]any{"id": "wf1"})
	case strings.HasSuffix(path, "/conversation"):
		conv := map[string]any{"messages": []any{}, "pending": w.pending}
		out(conv)
	case what == "GET /projects/p1":
		out(map[string]any{"project": map[string]any{"id": "p1"}, "workflows": w.flows})
	case strings.HasPrefix(what, "GET /workflows/"):
		for _, f := range w.flows {
			if f.ID == last {
				out(f)
			}
		}
	case what == "GET /apps":
		out(w.apps)
	case strings.HasSuffix(path, "/data"):
		status, text := w.block(strings.Split(path, "/")[4])
		raw(status, text)
	case strings.HasPrefix(what, "GET /apps/"):
		for _, a := range w.apps {
			if a.ID == last {
				out(a)
			}
		}
	case what == "GET /tables":
		var list []map[string]any
		for name := range w.tables {
			list = append(list, map[string]any{"name": name})
		}
		out(list)
	case strings.HasSuffix(path, "/rows"):
		out(map[string]any{"rows": w.tables[strings.Split(path, "/")[2]]})
	case strings.HasPrefix(what, "GET /tables/"):
		raw(404, `{"error":{"message":"no such table"}}`)
	case what == "GET /executions":
		out(w.runs)
	case strings.HasPrefix(what, "GET /executions/"):
		for _, ex := range w.runs {
			if ex.ID == last {
				out(ex)
			}
		}
	case strings.HasSuffix(path, "/stop"):
		w.end(strings.Split(path, "/")[2], domain.StatusCanceled)
		out(map[string]any{"stopped": true})
	case what == "GET /waits":
		out(w.waits[r.URL.Query().Get("execution")])
	case strings.HasPrefix(what, "POST /waits/"):
		status, text := w.decide(last, body)
		raw(status, text)
	case strings.HasSuffix(path, "/run"):
		status, text := w.run(body)
		raw(status, text)
	default: // a message to the assistant, a change of a step, a publication, a delete
		out(map[string]any{})
	}
}

// tried runs a scenario against the workshop and returns what it says is wrong.
func (w *workshop) tried(t *testing.T, expect string) []string {
	t.Helper()
	covServer(t, w.handle)
	quickly(t)
	out, _, _ := run(t, "assistant", "check", writeScenario(t, "scenario: Try\nask: build it\nexpect:\n"+expect), "-o", "json")
	var got []scenarioResult
	if err := json.Unmarshal([]byte(out), &got); err != nil || len(got) != 1 {
		t.Fatalf("%v\n%s", err, out)
	}
	return got[0].Problems
}

func step(id, kind string, params map[string]any) domain.Node {
	return domain.Node{ID: id, Name: id, Type: kind, Params: params}
}

func flowOf(steps ...domain.Node) domain.Workflow {
	return domain.Workflow{ID: "wf1", Name: "Orders", Graph: domain.Graph{Nodes: steps}}
}

func appOf(id, name, access string, blocks ...domain.AppBlock) domain.App {
	return domain.App{ID: id, Name: name, Access: access, Pages: []domain.AppPage{{Title: "All", Sections: []domain.AppSection{{Blocks: blocks}}}}}
}

// wants compares what a scenario found wrong with what it should find: each
// problem by a part of it, in order.
func wants(t *testing.T, got []string, want ...string) {
	t.Helper()
	ok := len(got) == len(want)
	for i := range want {
		ok = ok && strings.Contains(got[i], want[i])
	}
	if !ok {
		t.Errorf("it says\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// A webhook is called as another system does, at an address of the draft and
// without the key of who runs the scenario; the approval a run stops at gets
// the answer the scenario gives, and what is kept is looked up.
func TestScenarioCallsTheWebhook(t *testing.T) {
	purchases := func() *workshop {
		w := &workshop{tables: map[string][]map[string]any{"orders": nil}, waits: map[string][]wait{}}
		w.flows = []domain.Workflow{flowOf(step("Order", "trigger.webhook", map[string]any{"method": "ANY", "secret": "s"}), step("Ask", "core.approval", nil), step("Keep", "table.insert", nil))}
		keep := func(item any, how string) {
			w.tables["orders"] = append(w.tables["orders"], map[string]any{"id": len(w.tables["orders"]), "item": item, "how": how})
		}
		w.visit = func(path string, body map[string]any) (int, string) {
			if path != "/webhook-test/scenario-wf1" {
				return 404, "no such webhook"
			}
			if value, _ := body["value"].(float64); value > 1000 {
				id := w.begin(domain.StatusWaiting)
				w.waits[id] = []wait{{ID: "wait-" + id, Kind: "approval", NodeName: "Ask", Info: map[string]any{"item": body["item"]}}}
				return 202, `{"said":"Aguardando aprova\u00e7\u00e3o"}`
			}
			w.begin(domain.StatusSuccess)
			keep(body["item"], "automatic")
			return 200, `{"total":"1.234,50"}`
		}
		w.decide = func(id string, body map[string]any) (int, string) {
			run := strings.TrimPrefix(id, "wait-")
			keep(w.waits[run][0].Info["item"], fmt.Sprint(body["decision"]))
			w.end(run, domain.StatusSuccess)
			return 200, "{}"
		}
		return w
	}
	const expect = `  steps: [trigger.webhook, core.approval, "table.insert|table.upsert"]
  requests:
    - {send: {item: Pen, value: 10}, status: 200, says: [1234.5]}
    - {send: {item: Laptop, value: 4500}, approve: true, status: 202, says: [aguardando aprovacao]}
    - {send: {item: Desk, value: 3000}, approve: false}
  rows: [[Pen, automatic], [Laptop, approved], [Desk, rejected]]
  min_rows: 3
  unique: product|item
`
	w := purchases()
	wants(t, w.tried(t, expect))
	if did := strings.Join(w.did, "\n"); !strings.Contains(did, "POST /workflows/wf1/patch\nPOST /webhook-test/scenario-wf1") {
		t.Errorf("it did\n%s", did)
	}

	// The answers that are not the ones expected.
	wants(t, purchases().tried(t, `  requests:
    - {send: {item: Pen, value: 10}, status: 201, says: [999, total]}
    - {send: {item: Laptop, value: 4500}}
  rows: [[Pen, approved], [Chair]]
  min_rows: 5
  unique: colour
`), `was answered with 200, not 201: {"total":"1.234,50"}`, `does not say "999"`, `the run of the request {"item":"Laptop","value":4500} waits for an approval at "Ask", and the scenario gives none`,
		"1 rows in the tables it made, at least 5 expected", "no row with [Pen, approved] in the tables it made; the nearest is", "no row with [Chair] in the tables it made; one of them is", "no table it made has a column colour")

	// The same order twice is kept twice.
	wants(t, purchases().tried(t, "  requests:\n    - send: {item: Pen, value: 1}\n    - send: {item: Pen, value: 2}\n  unique: item\n"), `item "Pen" is more than once in the table orders`)

	// A call that nothing answers to, one that is refused, and a webhook read
	// with GET, whose values go in the address.
	w = purchases()
	w.visit = func(string, map[string]any) (int, string) { return 404, "not published" }
	wants(t, w.tried(t, "  requests:\n    - send: {item: Pen}\n"), `the request {"item":"Pen"} started nothing; the answer was 404 not published`)
	w = purchases()
	w.flows[0].Graph.Nodes[0].Params["method"] = "GET"
	w.visit = func(_ string, body map[string]any) (int, string) {
		w.begin(domain.StatusError, domain.NodeRun{NodeName: "Order", Status: domain.StatusSuccess}, domain.NodeRun{NodeName: "Keep", Status: domain.StatusError, Error: fmt.Sprint("no table for ", body["item"])})
		return 500, ""
	}
	wants(t, w.tried(t, "  requests:\n    - send: {item: Pen}\n"), `ended in error at the step "Keep": no table for Pen`)
	w = purchases()
	w.flows[0].Graph.Nodes = w.flows[0].Graph.Nodes[1:]
	wants(t, w.tried(t, "  requests:\n    - send: {item: Pen}\n"), "nothing could be sent to its webhook: no such step")
	w = purchases()
	w.refuse = "GET /executions/run-1"
	wants(t, w.tried(t, "  requests:\n    - send: {item: Pen}\n"), `the run of the request {"item":"Pen"} broken`)
}

// A form is filled in by the words of its labels: the one of an app, a public
// one first, or a hosted one.
func TestScenarioFillsTheForm(t *testing.T) {
	form := func(access string) domain.App {
		return appOf("a-"+access, "Quote", access, domain.AppBlock{ID: "b1", Type: "form",
			Props: map[string]any{"fields": []any{map[string]any{"column": "who", "label": "Seu nome"}, map[string]any{"column": "phone", "label": "Celular"},
				map[string]any{"column": "size", "label": "Tamanho", "options": "Pequeno, Médio"}, map[string]any{"column": "colour", "label": "Cor", "options": []any{"Azul", " "}}}}})
	}
	quotes := func() *workshop {
		w := &workshop{tables: map[string][]map[string]any{"quotes": nil}, waits: map[string][]wait{}, apps: []domain.App{form("internal"), form("public")}}
		w.flows = []domain.Workflow{flowOf(step("Called", "trigger.called", nil))}
		w.visit = func(path string, body map[string]any) (int, string) {
			switch {
			case path != "/apps/a-public/blocks/b1/submit":
				return 404, "another form: " + path
			case body["phone"] == nil:
				return 422, "phone is required"
			}
			w.tables["quotes"] = append(w.tables["quotes"], body)
			return 200, "{}"
		}
		return w
	}
	w := quotes()
	wants(t, w.tried(t, `  steps: [app.form]
  public: true
  mentions: [celular, pequeno]
  forms:
    - fill: {nome: Ana, "telefone|celular": 11 5555-0100, tamanho: medio, cor: azul}
    - {fill: {nome: Office}, refused: true}
  rows: [[Ana, 11 5555-0100, Médio, Azul]]
`))
	if did := strings.Join(w.did, "\n"); !strings.Contains(did, "POST /workflows/wf1/publish") {
		t.Errorf("the workflow that the form calls was not published:\n%s", did)
	}
	wants(t, quotes().tried(t, `  public: false
  mentions: [desconto]
  forms:
    - fill: {nome: Office}
    - fill: {endereço: Rua A}
    - {fill: {nome: Ana, celular: 1}, refused: true}
  rows: [[Carla]]
`), `nothing in its steps or apps mentions "desconto"`, "it is open to everybody, and nobody asked for that", `the form did not take {"nome":"Office"}: 422 phone is required`,
		`the form has no field for "endereço"; it asks for Seu nome, Celular, Tamanho, Cor`, "which it should refuse", "no row with [Carla]")
	w = quotes()
	w.refuse = "POST /workflows/wf1/publish"
	wants(t, w.tried(t, "  forms:\n    - fill: {nome: Ana, celular: 1}\n"), `the workflow "Orders" could not be published: broken`)

	// A hosted form starts a run.
	hosted := func() *workshop {
		w := &workshop{waits: map[string][]wait{}}
		w.flows = []domain.Workflow{flowOf(step("Form", "trigger.form", map[string]any{"fields": []any{map[string]any{"name": "mail", "label": "E-mail"}}}))}
		w.visit = func(path string, body map[string]any) (int, string) {
			if path != "/forms/scenario-wf1" || body["mail"] != "ana@example.com" {
				return 400, "mail"
			}
			w.begin(domain.StatusSuccess)
			return 200, "{}"
		}
		return w
	}
	wants(t, hosted().tried(t, "  public: true\n  forms:\n    - fill: {e-mail: ana@example.com}\n"))
	w = hosted()
	w.visit = func(string, map[string]any) (int, string) {
		w.runs = append([]execution{{ID: "run-1", Status: domain.StatusError, Error: "out of memory"}}, w.runs...)
		return 200, "{}"
	}
	wants(t, w.tried(t, "  forms:\n    - fill: {e-mail: a}\n"), `the run of the form with {"e-mail":"a"} ended in error: out of memory`)
	w = hosted()
	w.refuse = "GET /forms/"
	wants(t, w.tried(t, "  forms:\n    - fill: {e-mail: a}\n"), "its form does not open: broken")
	w = &workshop{flows: []domain.Workflow{flowOf()}}
	wants(t, w.tried(t, "  public: true\n  forms:\n    - fill: {e-mail: a}\n"), "nothing of it opens without signing in", "there is no form to fill in")
}

// Runs of the draft are followed to their end: a date is not waited for, and a
// call nobody makes stops them.
func TestScenarioRunsTheDraft(t *testing.T) {
	daily := func(kind string) *workshop {
		w := &workshop{tables: map[string][]map[string]any{"rates": {{"usd": 5.43}}}, waits: map[string][]wait{}}
		w.flows = []domain.Workflow{flowOf(step("At 9", "trigger.schedule", nil), step("Off", "http.request", nil))}
		w.flows[0].Graph.Nodes[1].Disabled = true
		w.run = func(body map[string]any) (int, string) {
			id := w.begin(domain.StatusWaiting, domain.NodeRun{NodeName: "Get", Output: map[string][]domain.Item{"main": {{"would": "write USD 5.43 & more"}}}})
			w.waits[id] = []wait{{ID: "w-" + id, Kind: kind, NodeName: "Until 10"}}
			return 200, `{"executionId":"` + id + `"}`
		}
		w.decide = func(id string, _ map[string]any) (int, string) {
			w.end(strings.TrimPrefix(id, "w-"), domain.StatusSuccess)
			return 200, "{}"
		}
		return w
	}
	wants(t, daily("time").tried(t, "  steps: [trigger.schedule]\n  min_steps: 1\n  max_steps: 1\n  runs: 2\n  check_run: true\n  plans: [5.43, usd]\n  min_rows: 1\n"))
	wants(t, daily("webhook").tried(t, "  steps: [http.request]\n  min_steps: 2\n  runs: 1\n  check_run: true\n"),
		"no http.request", "1 steps, at least 2 expected", `the check run waits for a call at "Until 10", and the scenario makes none`, `the run waits for a call at "Until 10"`)
	w := daily("time")
	w.flows[0].Graph.Nodes[1].Disabled = false
	wants(t, w.tried(t, "  max_steps: 1\n  check_run: true\n  plans: [BRL]\n"), "2 steps, at most 1 expected", "the check run has no BRL in what it would do")
	w = daily("time")
	w.decide = func(string, map[string]any) (int, string) { return 409, `{"error":{"message":"it is over"}}` }
	wants(t, w.tried(t, "  runs: 1\n"), `the run did not take the answer to "Until 10": it is over`)
	w = daily("time")
	w.refuse = "POST /workflows/wf1/run"
	wants(t, w.tried(t, "  check_run: true\n  runs: 3\n"), "the check run did not start: broken", "the draft did not run: broken")
	w = daily("time")
	w.refuse = "GET /waits"
	wants(t, w.tried(t, "  runs: 1\n"), "the run broken")
	for _, what := range []string{"GET /tables", "GET /executions", "GET /projects/p1", "GET /apps", "GET /workflows/wf1", "POST /projects", "POST /workflows", "POST /workflows/wf1/conversation/messages", "GET /workflows/wf1/conversation"} {
		w = daily("time")
		w.refuse = what
		if got := w.tried(t, "  runs: 1\n  min_rows: 1\n"); len(got) == 0 || !strings.Contains(strings.Join(got, "\n"), "broken") {
			t.Errorf("%s fails: %q", what, got)
		}
	}
	w = daily("time")
	w.refuse = "GET /tables/rates/rows"
	wants(t, w.tried(t, "  min_rows: 1\n"), "the table rates could not be read: broken", "0 rows in the tables it made, at least 1 expected")
}

// Every block that reads a table has to show something.
func TestScenarioLooksAtTheBlocks(t *testing.T) {
	page := func(blocks ...domain.AppBlock) *workshop {
		return &workshop{flows: []domain.Workflow{flowOf()}, apps: []domain.App{appOf("a1", "Rates", "internal", blocks...)},
			block: func(id string) (int, string) {
				return map[string]int{"broken": 500}[id] + 200*map[string]int{"n": 1, "c": 1, "t": 1, "empty": 1}[id],
					map[string]string{"n": `{"value":3}`, "c": `{"points":[1]}`, "t": `{"rows":[1]}`, "empty": `{"rows":[]}`, "broken": `{"error":{"message":"no such column"}}`}[id]
			}}
	}
	titled := func(id, kind, name string) domain.AppBlock {
		return domain.AppBlock{ID: id, Type: kind, Props: map[string]any{map[string]string{"stat": "label"}[kind] + map[string]string{"chart": "title", "table": "title", "list": "title"}[kind]: name}}
	}
	wants(t, page(titled("x", "text", ""), titled("n", "stat", "Today"), titled("c", "chart", "Month"), titled("t", "table", "All")).tried(t, "  filled: true\n"))
	wants(t, page(titled("empty", "list", "News"), titled("broken", "stat", "Total")).tried(t, "  filled: true\n"),
		`the list "News" of the app "Rates" shows nothing`, `the stat "Total" of the app "Rates" fails: no such column`)
	wants(t, page(titled("x", "text", "")).tried(t, "  filled: true\n"), "it has no app that shows data")
}

// The tables a scenario starts from are its own, with the dates written for
// today; the ones it made are looked at without them.
func TestScenarioStartsFromTables(t *testing.T) {
	given := func(t *testing.T, w *workshop) (string, error) {
		covServer(t, w.handle)
		quickly(t)
		out, _, err := run(t, "assistant", "check", writeScenario(t, "scenario: Try\nask: build it\ngiven:\n  sales: |\n    day,total\n    today,10\nexpect:\n  min_rows: 1\n"))
		return out, err
	}
	w := &workshop{flows: []domain.Workflow{flowOf()}, tables: map[string][]map[string]any{"sales": {{"total": 10}}}}
	if out, err := given(t, w); err == nil || !strings.Contains(out, "0 rows in the tables it made") {
		t.Errorf("the table it started from was counted: %v\n%s", err, out)
	}
	if did := strings.Join(w.did, "\n"); !strings.Contains(did, "POST /tables/sales/import\nPATCH /tables/sales\n") || !strings.Contains(did, "DELETE /tables/sales\nDELETE /projects/p1") {
		t.Errorf("it did\n%s", did)
	}
	for _, what := range []string{"POST /tables/sales/import", "PATCH /tables/sales", "GET /tables/sales"} {
		if out, err := given(t, &workshop{flows: []domain.Workflow{flowOf()}, refuse: what}); err == nil || !strings.Contains(out, "broken") {
			t.Errorf("%s fails: %v\n%s", what, err, out)
		}
	}
	// One of the workspace with that name stays as it is, and the scenario
	// does not run.
	covServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && !strings.HasSuffix(r.URL.Path, "/projects") && !strings.HasSuffix(r.URL.Path, "/projects/p1") {
			t.Errorf("it did %s %s", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"id":"p1"}`)
	})
	out, _, err := run(t, "assistant", "check", writeScenario(t, "scenario: Try\nask: build it\ngiven: {sales: \"a\\n1\"}\n"))
	if err == nil || !strings.Contains(out, `the workspace already has a table "sales"`) {
		t.Errorf("a table that is there: %v\n%s", err, out)
	}
}

// A form for a connection is closed, and the work goes on without it.
func TestScenarioClosesTheConnectionForm(t *testing.T) {
	w := &workshop{flows: []domain.Workflow{flowOf()}, pending: []map[string]any{{"id": "i1", "kind": "credential", "credentialType": "smtp"}}}
	covServer(t, func(rw http.ResponseWriter, r *http.Request) {
		w.handle(rw, r)
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.did) > 0 && w.did[len(w.did)-1] == "POST /interactions/i1" {
			w.pending = nil
		}
	})
	quickly(t)
	if out, _, err := run(t, "assistant", "check", writeScenario(t, "scenario: Try\nask: build it\n")); err != nil || !strings.Contains(out, "passed") {
		t.Errorf("%v\n%s", err, out)
	}
	w = &workshop{flows: []domain.Workflow{flowOf()}, pending: []map[string]any{{"id": "i1", "kind": "credential"}}, refuse: "POST /interactions/i1"}
	covServer(t, w.handle)
	if out, _, err := run(t, "assistant", "check", writeScenario(t, "scenario: Try\nask: build it\n")); err == nil || !strings.Contains(out, "broken") {
		t.Errorf("it could not be closed: %v\n%s", err, out)
	}
	if got := choices(7); len(got) != 0 {
		t.Errorf("options that are none: %v", got)
	}
	if got := choices(`Pequeno\nMédio, com tampa`); len(got) != 2 || got[1] != "Médio, com tampa" {
		t.Errorf("a line each: %q", got)
	}
}
