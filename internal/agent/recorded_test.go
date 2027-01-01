package agent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/agent"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/eventbus"
)

// What the model and the command-line tools are sent is written in testdata:
// a change of the library that changes it is seen here.

// record is what a test saw, with what differs each time given a name.
type record struct {
	strings.Builder
	ids map[string]string
}

var (
	anID   = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{16,64}`)
	nowIs  = regexp.MustCompile(`now: [^;\]]*`)
	atTime = regexp.MustCompile(`"\d{4}-\d\d-\d\dT[^"]*"`)
)

func (r *record) add(what string, v any) {
	b, err := json.MarshalIndent(v, "", " ")
	if s, ok := v.(string); ok {
		b, err = []byte(s), nil
	}
	if err != nil {
		b = []byte(err.Error())
	}
	text := atTime.ReplaceAllString(nowIs.ReplaceAllString(string(b), "now: NOW"), `"TIME"`)
	text = anID.ReplaceAllStringFunc(text, func(id string) string {
		if r.ids[id] == "" {
			r.ids[id] = fmt.Sprintf("ID%d", len(r.ids)+1)
		}
		return r.ids[id]
	})
	// A letter repeated many times is written once, with how many there were.
	var short strings.Builder
	for i := 0; i < len(text); {
		n := 1
		for i+n < len(text) && text[i+n] == text[i] {
			n++
		}
		if n > 20 && text[i] != ' ' {
			fmt.Fprintf(&short, "%c(%d times)", text[i], n)
		} else {
			short.WriteString(text[i : i+n])
		}
		i += n
	}
	fmt.Fprintf(r, "== %s\n%s\n", what, strings.TrimSpace(short.String()))
}

func (r *record) compare(t *testing.T, file string) {
	t.Helper()
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if r.String() == string(want) {
		return
	}
	g, w := strings.Split(r.String(), "\n"), strings.Split(string(want), "\n")
	for i := range min(len(g), len(w)) {
		if g[i] != w[i] {
			t.Fatalf("%s, line %d is now\n%s\nand was\n%s", file, i+1, g[i], w[i])
		}
	}
	t.Fatalf("%s: %d lines, there were %d", file, len(g), len(w))
}

// windowed is a scripted model with a window of its own, which may refuse one
// request as too long.
type windowed struct {
	scripted
	window  int
	tooLong bool
}

func (w *windowed) ContextWindow(context.Context, string) int { return w.window }
func (w *windowed) Get(context.Context, string, string) (llm.Provider, llm.Info, error) {
	return w, llm.Info{ID: "fake", Kind: "fake", Name: "Fake"}, nil
}
func (w *windowed) Stream(ctx context.Context, req llm.Request, on func(llm.Event)) (*llm.Response, error) {
	if w.tooLong {
		w.tooLong = false
		return nil, &llm.HTTPError{Status: 400, Body: "maximum context length exceeded"}
	}
	return w.scripted.Stream(ctx, req, on)
}

// ended waits for a turn to end and returns the events of the topic meanwhile.
func ended(t *testing.T, events <-chan eventbus.Event, keep ...string) []any {
	t.Helper()
	var out []any
	for {
		select {
		case ev := <-events:
			for _, k := range keep {
				if ev.Type == k {
					out = append(out, map[string]any{ev.Type: ev.Data})
				}
			}
			if ev.Type == "agent.finished" {
				return out
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the turn did not end")
		}
	}
}

func TestSummariesAsRecorded(t *testing.T) {
	rec := &record{ids: map[string]string{}}
	for _, c := range []struct {
		name   string
		window int
		long   int // characters of each old answer
	}{{"small window", 8192, 2500}, {"normal window", 128000, 60000}} {
		f := setup(t)
		say := func(role string, parts ...llm.Part) {
			t.Helper()
			b, _ := json.Marshal(parts)
			if err := f.st.AddMessage(t.Context(), &domain.Message{ConversationID: f.conv.ID, Role: role, Parts: b}); err != nil {
				t.Fatal(err)
			}
		}
		words := func(s string) llm.Part { return llm.Part{Type: "text", Text: s} }
		for i := range 8 {
			id := fmt.Sprintf("c%d", i)
			say("user", words(fmt.Sprintf("request %d", i)), llm.Part{Type: "text", Text: "note", Hidden: true})
			say("assistant", words("on it "), call(id, "get_workflow", map[string]any{"q": strings.Repeat("q", 1000)}))
			say("user", llm.Part{Type: "tool_result", ID: id, Name: "get_workflow", Content: strings.Repeat("r", 4000), IsError: i == 3})
			say("assistant", words(fmt.Sprintf("answer %d ", i)+strings.Repeat("z", c.long)))
		}
		gist := func(s string) llm.Message { return llm.Message{Role: "assistant", Parts: []llm.Part{words(s)}} }
		model := &windowed{window: c.window}
		ag := agent.New(f.st, f.eng, model, f.bus, f.log)
		events, stop := f.bus.Subscribe(eventbus.WorkflowTopic(f.wf.ID))
		defer stop()
		after := func(what string) {
			t.Helper()
			seen := ended(t, events, "agent.compacting", "agent.retry")
			for i, r := range model.seen {
				if i > 0 && len(r.Tools) == 0 || i == 0 && r.MaxTokens < 5000 && len(r.Tools) == 0 {
					rec.add(fmt.Sprintf("%s, %s: request %d", c.name, what, i), r)
				} else { // a step of the turn: its conversation
					rec.add(fmt.Sprintf("%s, %s: request %d", c.name, what, i), r.Messages)
				}
			}
			rec.add(c.name+", "+what+": events", seen)
			msgs, err := f.st.Messages(t.Context(), f.conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			for i, m := range msgs {
				if strings.Contains(string(m.Parts), `"type":"summary"`) {
					rec.add(fmt.Sprintf("%s, %s: message %d of %d, %s %s", c.name, what, i, len(msgs), m.Role, m.Model), string(m.Parts))
				}
				for j := range msgs { // the message that a summary keeps from
					if strings.Contains(string(m.Parts), msgs[j].ID) {
						rec.add("it keeps from", fmt.Sprint(j))
					}
				}
			}
			model.seen = nil
			usage, err := ag.ContextUsage(t.Context(), *f.u, *f.wf, f.conv, agent.Options{Mode: domain.AgentAuto})
			if err != nil {
				t.Fatal(err)
			}
			usage.Used = 0 // the prompt is in it
			rec.add(c.name+", "+what+": the window", usage)
		}

		// The conversation is near the window: the turn summarises first.
		model.turns = []llm.Message{gist(" the gist \n"), gist("done")}
		if _, err := ag.Send(*f.u, *f.wf, f.conv, "go on", agent.Options{Mode: domain.AgentAuto}); err != nil {
			t.Fatal(err)
		}
		after("a turn")
		// On request, with the summary there is and something to keep.
		model.turns = []llm.Message{gist("the gist, again")}
		if err := ag.Compact(*f.u, *f.wf, f.conv, " the names ", agent.Options{Mode: domain.AgentAuto, Effort: "off"}); err != nil {
			t.Fatal(err)
		}
		after("on request")
		// The model refused the length.
		model.tooLong = true
		model.turns = []llm.Message{gist("all of it"), gist("done")}
		if _, err := ag.Send(*f.u, *f.wf, f.conv, "and now?", agent.Options{Mode: domain.AgentAuto}); err != nil {
			t.Fatal(err)
		}
		after("too long")
		// A model that says nothing leaves the conversation as it is.
		model.turns = []llm.Message{gist(" ")}
		if err := ag.Compact(*f.u, *f.wf, f.conv, "", agent.Options{Mode: domain.AgentAuto}); err != nil {
			t.Fatal(err)
		}
		after("an empty summary")
		rec.add(c.name+", an empty summary: the turn", ag.LastError(f.conv.ID))
	}
	rec.compare(t, "testdata/summaries.txt")
}

// cliAgent is a command-line tool that does what each turn says.
type cliAgent struct {
	scripted
	turn func(t llm.ExternalTurn, on func(llm.ExternalEvent)) (llm.ExternalResult, error)
}

func (c *cliAgent) Get(context.Context, string, string) (llm.Provider, llm.Info, error) {
	return c, llm.Info{ID: "ext", Kind: "fakecli", Name: "Fake CLI"}, nil
}
func (c *cliAgent) Turn(_ context.Context, t llm.ExternalTurn, on func(llm.ExternalEvent)) (llm.ExternalResult, error) {
	return c.turn(t, on)
}

func TestMCPAsRecorded(t *testing.T) {
	f := setup(t)
	rec := &record{ids: map[string]string{}}
	cli := &cliAgent{}
	ag := agent.New(f.st, f.eng, cli, f.bus, f.log)
	srv := httptest.NewServer(http.HandlerFunc(ag.ServeMCP))
	defer srv.Close()
	ag.SetMCPURL(srv.URL)
	events, stop := f.bus.Subscribe(eventbus.WorkflowTopic(f.wf.ID))
	defer stop()

	ask := func(what, method, auth, body string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL, strings.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		text := string(b)
		if strings.Contains(body, "tools/list") { // what each tool says is not of the protocol
			var out struct {
				Result struct {
					Tools []map[string]any `json:"tools"`
				} `json:"result"`
			}
			_ = json.Unmarshal(b, &out)
			var names []string
			for _, tool := range out.Result.Tools {
				_, about := tool["description"].(string)
				_, schema := tool["inputSchema"].(map[string]any)
				names = append(names, fmt.Sprintf("%s described=%t schema=%t fields=%d", tool["name"], about, schema, len(tool)))
			}
			text = strings.Join(names, "\n")
		}
		rec.add(what, fmt.Sprintf("%s %s %s\n%s", resp.Status, resp.Header.Get("Content-Type"), resp.Header.Get("Allow"), text))
	}
	rpc := func(id, method, params string) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":%q,"params":%s}`, id, method, params)
	}
	turn := func(what, text string) {
		t.Helper()
		if _, err := ag.Send(*f.u, *f.wf, f.conv, text, agent.Options{Mode: domain.AgentAuto, Model: "m1", Effort: "low"}); err != nil {
			t.Fatal(err)
		}
		rec.add(what+": events", ended(t, events, "agent.tool", "agent.delta", "agent.thinking", "agent.finished"))
	}
	given := func(x llm.ExternalTurn) {
		if i := strings.Index(x.Instructions, "\n\n## Tools\n"); i >= 0 {
			x.Instructions = x.Instructions[i:]
		}
		x.MCPURL = strings.ReplaceAll(x.MCPURL, srv.URL, "URL")
		rec.add("the turn", x)
	}

	old := ""
	cli.turn = func(x llm.ExternalTurn, on func(llm.ExternalEvent)) (llm.ExternalResult, error) {
		given(x)
		old = "Bearer " + x.MCPToken
		on(llm.ExternalEvent{Type: "thinking", Text: "hm"})
		on(llm.ExternalEvent{Type: "text", Text: "before the session"})
		on(llm.ExternalEvent{Type: "session", Text: "s1"})
		ask("GET", "GET", old, "")
		ask("no token", "POST", "", rpc("1", "ping", "{}"))
		ask("a wrong token", "POST", "Bearer nope", rpc("1", "ping", "{}"))
		ask("not JSON", "POST", old, "{")
		ask("a batch that is not JSON", "POST", old, "[{]")
		ask("initialize", "POST", old, rpc("0", "initialize", `{"protocolVersion":"2025-03-26"}`))
		ask("initialize, no version", "POST", old, rpc(`"a"`, "initialize", `{}`))
		ask("a notification", "POST", old, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		ask("a batch", "POST", old, "["+rpc("1", "ping", "{}")+`,{"jsonrpc":"2.0","method":"x"},`+rpc("2", "ping", "{}")+"]")
		ask("another method", "POST", old, rpc("3", "resources/list", "{}"))
		ask("the tools", "POST", old, rpc("4", "tools/list", "{}"))
		ask("a call", "POST", old, rpc("5", "tools/call", `{"name":"list_workflows","arguments":{}}`))
		ask("a call without arguments", "POST", old, rpc("6", "tools/call", `{"name":"get_workflow"}`))
		ask("a call that fails", "POST", old, rpc("7", "tools/call", `{"name":"apply_patch","arguments":{"summary":"x","operations":[]}}`))
		ask("a call without a name", "POST", old, rpc("8", "tools/call", `{}`))
		on(llm.ExternalEvent{Type: "text", Text: "one"})
		return llm.ExternalResult{SessionID: "s1", Text: "one"}, nil
	}
	turn("the first turn", "first")
	ask("the token of a turn that ended", "POST", old, rpc("1", "ping", "{}"))

	cli.turn = func(x llm.ExternalTurn, on func(llm.ExternalEvent)) (llm.ExternalResult, error) {
		given(x)
		on(llm.ExternalEvent{Type: "text", Text: "two"})
		return llm.ExternalResult{SessionID: "s1", Text: "two"}, nil
	}
	turn("a session that goes on", "second")

	cli.turn = func(x llm.ExternalTurn, on func(llm.ExternalEvent)) (llm.ExternalResult, error) {
		given(x)
		if x.SessionID != "" {
			return llm.ExternalResult{}, fmt.Errorf("fake: %w", llm.ErrSessionNotFound)
		}
		on(llm.ExternalEvent{Type: "session", Text: "s2"})
		on(llm.ExternalEvent{Type: "text", Text: "three"})
		return llm.ExternalResult{SessionID: "s2", Text: "three"}, nil
	}
	turn("a session that is gone", "third")

	msgs, err := f.st.Messages(t.Context(), f.conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		rec.add(fmt.Sprintf("kept: %s %s %s", m.Role, m.Provider, m.Model), string(m.Parts))
	}
	ag.SetMCPURL("")
	turn("no address", "fourth")
	rec.compare(t, "testdata/mcp.txt")
}
