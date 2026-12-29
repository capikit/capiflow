package ctl

import (
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

const (
	twoRooms     = `[{"id":"r1","name":"Product","agents":["Writer","Critic"],"busy":true,"updatedAt":"2026-12-01T12:00:00Z"},{"id":"r2","name":"Daily report","workflowId":"w1","workflowName":"Daily report","updatedAt":"2026-12-01T12:00:00Z"}]`
	twoProviders = `[{"id":"a1","name":"Claude","kind":"anthropic","defaultModel":"claude-sonnet-5-5"},{"id":"a2","name":"Local","kind":"ollama","baseUrl":"http://192.0.2.10:11434"},{"id":"a3","name":"Given","kind":"openai","fromEnv":true}]`
)

func TestRooms(t *testing.T) {
	answers := map[string]string{"GET ws/rooms": twoRooms, "GET ws/workflows": twoFlows, "GET ws/providers": twoProviders,
		"GET ws/rooms/r1": `{"room":{"id":"r1","name":"Product","plainCalls":"everyone"},"busy":true,"participants":[{"id":"p1","name":"Writer","providerId":"a1","instruction":"You write\nshort texts."},{"id":"p2","name":"Critic","providerId":"gone","model":"qwen3"}],` +
			`"decisions":[{"authorName":"Ana","text":"Only\ntwo pages"}],"tasks":[{"assigneeId":"p1","state":"proposed","scope":"Write the first page"}]}`,
		"GET ws/rooms/r2": `{"room":{"id":"r2","name":"Daily report","plainCalls":"nobody"}}`,
		"POST ws/rooms":   `{"room":{"id":"r3","name":"Team"}}`, "DELETE ws/rooms/r1": "204 "}
	srv := play(t, answers)
	if out, _, err := run(t, "room"); err != nil || flat(out) != "NAME WORKFLOW AGENTS ANSWERING CHANGED Product - Writer, Critic yes 2026-12-01 Daily report Daily report - no 2026-12-01" {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	if _, _, err := run(t, "rooms", "ls", "--workflow", "Daily report", "-o", "json"); err != nil || srv.took()[1] != "GET ws/rooms?workflow=w1" {
		t.Errorf("the room of a workflow: %v", err)
	}
	out, _, err := run(t, "room", "show", "product")
	want := `Product (without @, everyone answers)

Agents:
NAME     PROVIDER  MODEL  INSTRUCTION
@Writer  Claude    -      You write short texts.
@Critic  gone      qwen3  -

Decisions:
  - [Ana] Only two pages

Tasks:
  - Writer, proposed: Write the first page

(the agents are answering)
`
	if err != nil || out != want {
		t.Errorf("show: %v\n%s\nwant\n%s", err, out, want)
	}
	if out, _, err := run(t, "room", "show", "Daily report"); err != nil || strings.Contains(out, "Decisions") || strings.Contains(out, "Tasks") || strings.Contains(out, "answering") {
		t.Errorf("show an empty one: %v\n%s", err, out)
	}
	if out, _, err := run(t, "room", "show", "r1", "-o", "json"); err != nil || !strings.Contains(out, `"plainCalls": "everyone"`) {
		t.Errorf("show for programs: %v\n%s", err, out)
	}
	agent := func(name, provider, model string) map[string]any {
		return map[string]any{"name": name, "providerId": provider, "model": model}
	}
	checkChanges(t, srv, "room", []change{
		{"create Team --agent Writer=claude --agent Critic=Local:qwen3:8b --without-at nobody", "POST ws/rooms", map[string]any{"name": "Team", "plainCalls": "nobody", "participants": []any{agent("Writer", "a1", ""), agent("Critic", "a2", "qwen3:8b")}}, "Created room \"Team\" (r3).\n"},
		{`create --workflow "Daily report"`, "POST ws/rooms", map[string]any{"workflowId": "w1", "plainCalls": "everyone", "participants": []any{}}, "The room of the workflow is \"Team\" (r3).\n"},
	})
	atTerminal(t, "Product", "no")
	if out, _, err := run(t, "room", "delete", "product"); err != nil || out != "Deleted room \"Product\".\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	checkRefusals(t, "room", map[string]string{"delete Product": "nothing was deleted", "show Nope": `no room named "Nope" (capiflow room lists them)`, "log Nope": `no room named "Nope"`, "say Nope hi": `no room named "Nope"`, "delete Nope": `no room named "Nope"`, "list --workflow Nope": `no workflow named "Nope"`,
		"create": "", "create Team --workflow News": "", "create Team --agent Writer": `--agent "Writer": write it as Name=Provider or Name=Provider:model`, "create Team --agent =Claude": "write it as Name=Provider", "create Team --agent Writer=Nope": `no AI provider named "Nope"`, "create --workflow Nope": `no workflow named "Nope"`})
	checkBroken(t, answers, "room", map[string]string{"": "GET ws/rooms", "show r1": "GET ws/rooms/r1", "show r2": "GET ws/providers", "create Team": "POST ws/rooms", "delete r1 --yes": "DELETE ws/rooms/r1"})
}

func TestRoomTalk(t *testing.T) {
	quickly(t)
	const messages = "ws/rooms/r1/messages"
	mine := `{"id":"m1","authorKind":"user","authorName":"Ana","text":"Two ideas?","decision":true,"state":"answered"}`
	thinking := `{"id":"m2","authorKind":"agent","authorName":"Writer","state":"thinking"},{"id":"m3","authorKind":"agent","authorName":"Critic","state":"thinking"}`
	first := `{"id":"m2","authorKind":"agent","authorName":"Writer","model":"small","state":"answered","text":"One.\nTwo."}`
	failed := `{"id":"m3","authorKind":"agent","authorName":"Critic","state":"failed","error":"no credit left"}`
	answers := map[string]string{"GET ws/rooms": twoRooms, "POST " + messages: `{"answers":[` + thinking + `]}`,
		"GET " + messages: strings.Join([]string{`{"messages":[` + mine + "," + thinking + "]}", `{"messages":[` + mine + "," + first + "]}", `{"messages":[` + mine + "," + first + "," + failed + "]}"}, "\n")}
	srv := play(t, answers)
	said := "       @Writer (small)  m2\n  One.\n  Two.\n\n       @Critic [failed]  m3\n  (no credit left)\n\n"
	checkChanges(t, srv, "room", []change{
		{`say Product "Two ideas?" --reply-to m0 --accept-providers`, "POST " + messages, map[string]any{"text": "Two ideas?", "replyTo": "m0", "acknowledge": true}, said},
		{`say Product "Two ideas?" --no-wait`, "POST " + messages, map[string]any{"text": "Two ideas?", "replyTo": "", "acknowledge": false}, "Sent. Read the answers with: capiflow room log Product\n"},
	})
	srv.took()
	if out, _, err := run(t, "room", "log", "Product", "--last", "10"); err != nil || out != "       Ana [decision]  m1\n  Two ideas?\n\n"+said || srv.took()[1] != "GET "+messages+"?limit=10" {
		t.Errorf("log: %v\n%s", err, out)
	}
	if out, _, err := run(t, "room", "logs", "Product", "--last", "0", "-o", "json"); err != nil || !strings.Contains(out, `"text": "Two ideas?"`) || srv.took()[1] != "GET "+messages+"?limit=500" {
		t.Errorf("log for programs: %v\n%s", err, out)
	}
	checkBroken(t, answers, "room", map[string]string{"say Product hi": "POST " + messages, "say r1 hi": "GET " + messages, "log Product": "GET " + messages})

	// Nobody to answer; nobody wrote yet; the providers were not agreed to;
	// they take too long; interrupted.
	answers["POST "+messages], answers["GET "+messages] = `{"answers":[]}`, `{"messages":[]}`
	play(t, answers)
	if out, _, err := run(t, "room", "say", "Product", "hello"); err != nil || out != "Sent. No agent was called.\n" {
		t.Errorf("nobody called: %v %q", err, out)
	}
	if out, _, err := run(t, "room", "log", "Product"); err != nil || out != "Nobody wrote in it yet. Begin with: capiflow room say Product MESSAGE\n" {
		t.Errorf("nobody wrote: %v %q", err, out)
	}
	answers["POST "+messages] = `409 {"error":{"code":"acknowledge","message":"what is in the room goes to Claude"}}`
	play(t, answers)
	checkRefusals(t, "room", map[string]string{"say Product hello": "what is in the room goes to Claude; to agree, run it again with --accept-providers"})
	answers["POST "+messages], answers["GET "+messages] = `{"answers":[`+thinking+`]}`, `{"messages":[`+thinking+"]}"
	play(t, answers)
	checkRefusals(t, "room", map[string]string{"say Product hello --timeout 20ms": "the agents are still answering after 20ms; read what they say with: capiflow room log Product"})
	waitEvery = time.Minute
	c, err := connect()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.hearAnswers(cancelled(t), room{}, []domain.RoomMessage{{ID: "m2"}}, time.Minute); err == nil {
		t.Error("it goes on after it was interrupted")
	}
}
