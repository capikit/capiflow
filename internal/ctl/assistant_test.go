package ctl

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	saidBefore = `{"messages":[{"id":"m1","role":"user","createdAt":"2026-12-01T12:00:00Z","parts":[{"type":"text","text":"Keep the dollar rate"}]},{"id":"m2","role":"assistant","createdAt":"2026-12-01T12:01:00Z","parts":[{"type":"text","text":"I will. "},{"type":"text","hidden":true,"text":"a secret plan"},{"type":"tool_call","name":"edit_workflow"}]},` +
		`{"id":"m3","role":"user","createdAt":"2026-12-01T12:02:00Z","parts":[{"type":"tool_result","name":"edit_workflow","isError":true,"content":"no step Save"},{"type":"tool_result","name":"edit_workflow","content":"ok"}]},{"id":"m4","role":"user","createdAt":"2026-12-01T12:02:00Z","parts":[{"type":"tool_result","name":"x","content":"ok"}]},{"id":"m5","role":"assistant","createdAt":"2026-12-02T12:00:00Z","parts":[{"type":"summary","text":"They want the dollar."}]}]`
	oneQuestion = `[{"id":"q1","kind":"question","questions":[{"id":"day","question":"Which day?"},{"id":"format","question":"CSV or JSON?"}]}]`
)

func TestAssistantConversation(t *testing.T) {
	const at, ofWorkflow = "GET ws/assistant/conversation", "GET ws/workflows/w1/conversation"
	answers := map[string]string{"GET ws/workflows": twoFlows, at: saidBefore + `,"busy":true}`, at + "/context": `{"model":"small","used":5000,"window":20000,"compactAt":16000}`,
		ofWorkflow: `{"messages":[]}`, ofWorkflow + "/context": `{}`}
	srv := play(t, answers)
	out, _, err := run(t, "assistant")
	for _, want := range []string{" user:\nKeep the dollar rate\n\n", " assistant:\nI will.\n  · edit_workflow\n\n", " tools:\n  ✗ edit_workflow failed: no step Save\n\n", " assistant:\n[older messages summarised for the model]\nThey want the dollar.\n\n",
		"(the assistant is working)\nContext (small): about 5000 of 20000 tokens (25%); older messages are summarised at 16000.\n"} {
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%v, no %q in\n%s", err, want, out)
		}
	}
	if strings.Contains(out, "secret plan") || strings.Count(out, "── ") != 2 {
		t.Errorf("it shows\n%s", out)
	}
	if out, _, err := run(t, "chat", "-", "--last", "1"); err != nil || strings.Contains(out, "dollar rate") || !strings.Contains(out, "They want the dollar.") {
		t.Errorf("--last 1: %v\n%s", err, out)
	}
	if out, _, err := run(t, "assistant", "--last", "0", "-o", "json"); err != nil || !strings.Contains(out, `"busy": true`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	if out, _, err := run(t, "assistant", "daily report"); err != nil || out != "Nothing was said yet. Begin with: capiflow assistant ask \"Daily report\" MESSAGE\n" {
		t.Errorf("of a workflow: %v\n%s", err, out)
	}
	srv.answers[at] = []string{`{"messages":[],"busy":true,"pending":` + oneQuestion + `}`}
	srv.answers[at+"/context"] = []string{refusing(404, "no provider")}
	if out, _, err := run(t, "assistant"); err != nil || out != "Nothing was said yet. Begin with: capiflow assistant ask MESSAGE\n(the assistant waits for your answer to go on: capiflow assistant interactions)\n" {
		t.Errorf("it waits for an answer: %v\n%s", err, out)
	}
	checkRefusals(t, "assistant", map[string]string{"Nope": `no workflow named "Nope"`, "stop Nope": `no workflow named "Nope"`, "compact Nope": `no workflow named "Nope"`, "interactions Nope": `no workflow named "Nope"`, "ask Nope hello": `no workflow named "Nope"`})
	checkBroken(t, answers, "assistant", map[string]string{"": at, "interactions": at, "ask hello": at})
}

func TestAssistantActs(t *testing.T) {
	const base = "POST ws/workflows/w1/conversation"
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/providers": `[{"id":"a1","name":"Main","kind":"anthropic"}]`,
		base + "/stop": "204 ", base + "/clear": "204 ", base + "/compact": "202 {}", "POST ws/assistant/conversation/stop": "204 ", "POST ws/assistant/conversation/compact": "202 {}"}
	srv := play(t, answers)
	checkChanges(t, srv, "assistant", []change{
		{`stop "Daily report"`, base + "/stop", map[string]any{}, "Stopped.\n"},
		{"stop", "POST ws/assistant/conversation/stop", map[string]any{}, "Stopped.\n"},
		{`clear "Daily report"`, base + "/clear", map[string]any{}, "Cleared.\n"},
		{`compact "Daily report" --focus "the columns" --provider main --model small`, base + "/compact", map[string]any{"focus": "the columns", "model": "small", "providerId": "a1"}, "Summarising. See it with: capiflow assistant \"Daily report\"\n"},
		{"compact", "POST ws/assistant/conversation/compact", map[string]any{"focus": "", "model": ""}, "Summarising. See it with: capiflow assistant\n"},
	})
	checkRefusals(t, "assistant", map[string]string{"compact --provider Nope": `no AI provider named "Nope"`})
	checkBroken(t, answers, "assistant", map[string]string{"stop": "POST ws/assistant/conversation/stop", "compact": "POST ws/assistant/conversation/compact"})
}

func TestAssistantAsk(t *testing.T) {
	quickly(t)
	t.Setenv("TZ", "America/Sao_Paulo")
	const conv, send = "GET ws/assistant/conversation", "POST ws/assistant/conversation/messages"
	mine := `{"id":"m6","role":"user","parts":[{"type":"text","text":"and the euro"}]}`
	first, second := `{"id":"m7","role":"assistant","parts":[{"type":"text","text":"Looking."}]}`, `{"id":"m8","role":"assistant","parts":[{"type":"text","text":"Done."}]}`
	started := strings.TrimSuffix(saidBefore, "]")
	talk := strings.Join([]string{saidBefore + "}", started + "," + mine + `],"busy":true}`, started + "," + mine + "," + first + `],"busy":true}`,
		started + "," + mine + "," + first + `],"busy":true,"pending":` + oneQuestion + `}`, started + "," + mine + "," + first + `],"busy":true,"pending":` + oneQuestion + `}`, started + "," + mine + "," + first + "," + second + `]}`}, "\n")
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/providers": `[{"id":"a1","name":"Main","kind":"anthropic"}]`, conv: talk, send: "202 {}",
		"GET ws/workflows/w1/conversation": `{"messages":[]}`, "POST ws/workflows/w1/conversation/messages": "202 {}"}
	srv := play(t, answers)
	out, _, err := run(t, "assistant", "ask", "and the euro", "--mode", "plan", "--provider", "Main", "--model", "small", "--effort", "low")
	want := "      assistant:\nLooking.\n\nThe assistant waits for you (question): day: Which day? | format: CSV or JSON?\n  capiflow assistant interactions answer q1 --answer day=... --answer format=...\n\n      assistant:\nDone.\n\n"
	if err != nil || out != want {
		t.Errorf("%v\n%s\nwant\n%s", err, out, want)
	}
	if got := srv.sent(t, send); !reflect.DeepEqual(got, map[string]any{"text": "and the euro", "mode": "plan", "model": "small", "effort": "low", "timezone": "America/Sao_Paulo", "providerId": "a1"}) {
		t.Errorf("it sent %v", got)
	}

	// To a workflow, without waiting.
	if out, _, err := run(t, "assistant", "ask", "Daily report", "send it at 9", "--no-wait"); err != nil || out != "Sent. Read the answer with: capiflow assistant \"Daily report\"\n" {
		t.Errorf("--no-wait: %v %q", err, out)
	}
	if got := srv.sent(t, "POST ws/workflows/w1/conversation/messages"); got["text"] != "send it at 9" || got["replaceFrom"] != nil {
		t.Errorf("it sent %v", got)
	}

	// In the place of the last message: the one a person wrote last.
	answers[conv] = strings.Join([]string{started + "," + mine + "," + first + "]}", started + "," + mine + "," + second + "]}"}, "\n")
	srv = play(t, answers)
	out, _, err = run(t, "assistant", "ask", "and the euro too", "--replace-last")
	if got := srv.sent(t, send); err != nil || got["replaceFrom"] != "m6" || out != "      assistant:\nDone.\n\n" {
		t.Errorf("--replace-last: %v, sent %v\n%s", err, got, out)
	}
	checkRefusals(t, "assistant ask", map[string]string{`"Daily report" x --replace-last`: "there is no message of yours to replace in this conversation", "x --provider Nope": `no AI provider named "Nope"`})
	checkBroken(t, answers, "assistant ask", map[string]string{"x": send})

	// It stops with an error; the server stops answering; it takes too long.
	for want, talk := range map[string]string{
		"the assistant stopped: no credit left": `{"messages":[]}` + "\n" + `{"messages":[],"lastError":"no credit left"}`,
		"broken":                                `{"messages":[]}` + "\n" + refusing(500, "broken"),
		"the assistant is still working after 20ms; read what it says with: capiflow assistant": `{"messages":[],"busy":true}`,
	} {
		answers[conv] = talk
		play(t, answers)
		if _, _, err := run(t, "assistant", "ask", "x", "--timeout", "20ms"); err == nil || err.Error() != want {
			t.Errorf("%v, want %s", err, want)
		}
	}
	// Interrupted while it waits.
	waitEvery = time.Minute
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.listen(cancelled(t), chat{path: "/x"}, 0, time.Minute); err == nil {
		t.Error("it goes on after it was interrupted")
	}
}

func TestInteractions(t *testing.T) {
	const post = "POST ws/interactions/q1"
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/assistant/conversation": `{"pending":` + oneQuestion + `}`, "GET ws/workflows/w1/conversation": `{}`,
		post: "204 ", "POST ws/interactions/q9": refusing(404, "gone"), "POST ws/interactions/q8": refusing(403, "only editors"), "GET ws/credentials": `[{"id":"c1","name":"Team chat","type":"http"}]`}
	srv := play(t, answers)
	if out, _, err := run(t, "assistant", "interactions"); err != nil || flat(out) != "ID KIND WAITS FOR q1 question day: Which day? | format: CSV or JSON?" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "assistant", "asks", "list", "Daily report"); err != nil || out != "The assistant waits for nothing in this conversation.\n" {
		t.Errorf("none: %v\n%s", err, out)
	}
	if out, _, err := run(t, "assistant", "interactions", "-o", "json"); err != nil || !strings.Contains(out, `"id": "q1"`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	checkChanges(t, srv, "assistant interactions", []change{
		{"approve q1", post, map[string]any{"approved": true, "message": ""}, "Sent.\n"},
		{`approve q1 --connection "team chat" -m "use this"`, post, map[string]any{"approved": true, "message": "use this", "answers": map[string]any{"credentialId": "c1"}}, "Sent.\n"},
		{`reject q1 -m "keep it"`, post, map[string]any{"approved": false, "message": "keep it"}, "Sent.\n"},
		{"answer q1 --answer format=csv --answer day=monday --answer day=friday --answer day=sunday", post, map[string]any{"approved": true, "message": "", "answers": map[string]any{"format": "csv", "day": []any{"monday", "friday", "sunday"}}}, "Sent.\n"},
	})
	checkRefusals(t, "assistant interactions", map[string]string{"answer q1": "give at least one --answer ID=VALUE", "answer q1 --answer csv": `"csv": use --answer ID=VALUE`, "approve q1 --connection Nope": `no connection named "Nope"`,
		"approve q9": "nothing with this id waits for an answer: it was answered, or its time ran out", "approve q8": "only editors"})

	about := map[string]any{"id": "0193b1", "name": "Daily report"}
	for want, r := range map[string]request{
		"Add a step": {"kind": "patch", "summary": "Add a step"},
		"-":          {"kind": "patch"},
		// Asked in the conversation of the workspace, which has no workflow of
		// its own, it says which one.
		`workflow "Daily report": Send it; added: Send, Log; removed: Old`: {"kind": "patch", "summary": "Send it", "workflow": about,
			"steps": map[string]any{"added": []any{"Send", "Log"}, "removed": []any{"Old"}}},
		`workflow "Daily report": wants to run risky steps (write risk): Send`: {"kind": "run", "risk": "write", "nodes": []any{"Send"}, "workflow": about},
		`wants to run risky steps (write risk): Send; in this test the assistant answers Ask the boss (approved), Wait for the payment (the call arrives), Wait a day (the time runs out)`: {
			"kind": "run", "risk": "write", "nodes": []any{"Send"}, "answers": []any{map[string]any{"step": "Ask the boss", "answer": "approved"},
				map[string]any{"step": "Wait for the payment", "answer": "call"}, map[string]any{"step": "Wait a day", "answer": "timeout"}}},
		"wants to delete columns of the table quotes, with what its 12 rows hold in them: phone, city": {
			"kind": "table", "table": "quotes", "columns": []any{"phone", "city"}, "rows": float64(12)},
		"needs a http connection: to call the bank": {"kind": "credential", "credentialType": "http", "reason": "to call the bank"},
	} {
		if got := r.asks(); got != want {
			t.Errorf("asks %q, want %q", got, want)
		}
	}
	for want, r := range map[string]request{
		"approve q1 (or reject)":                   {"kind": "patch", "id": "q1"},
		"approve q1 --connection NAME (or reject)": {"kind": "credential", "id": "q1"},
		"answer q1 --answer day=...":               {"kind": "question", "id": "q1", "questions": []any{map[string]any{"id": "day"}, "broken"}},
	} {
		if got := r.answered(); got != "capiflow assistant interactions "+want {
			t.Errorf("answered with %q, want %q", got, want)
		}
	}
}
