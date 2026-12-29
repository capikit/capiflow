package ctl

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

const (
	startedRun = `{"id":"e1","workflowId":"w1","workflowName":"Daily report","status":"running","mode":"manual","createdAt":"2026-12-02T12:00:00Z","startedAt":"2026-12-02T12:00:00Z","nodeRuns":[{"nodeName":"By hand","status":"success","durationMs":3,"output":{"main":[{}]}},{"nodeName":"Get the rate","status":"running"}]}`
	waitingRun = `{"id":"e1","workflowId":"w1","workflowName":"Daily report","status":"waiting","mode":"manual","createdAt":"2026-12-02T12:00:00Z","startedAt":"2026-12-02T12:00:00Z","nodeRuns":[{"nodeName":"By hand","status":"success","durationMs":3,"output":{"main":[{}]}},{"nodeName":"Get the rate","status":"success","durationMs":1500,"output":{"main":[{"usd":5.4},{"usd":5.5}]}},{"nodeName":"Ask Ana","status":"waiting"}]}`
	endedRun   = `{"id":"e1","workflowId":"w1","workflowName":"Daily report","status":"success","mode":"manual","createdAt":"2026-12-02T12:00:00Z","startedAt":"2026-12-02T12:00:00Z","finishedAt":"2026-12-02T12:03:20Z","nodeRuns":[{"nodeName":"By hand","status":"success","durationMs":3,"output":{"main":[{}]}},{"nodeName":"Get the rate","status":"success","durationMs":1500,"output":{"main":[{"usd":5.4},{"usd":5.5}]},"input":[{"day":"2026-12-02"}],"logs":[{"time":"2026-12-02T12:00:01Z","message":"asked the bank"}]},` +
		`{"nodeName":"Ask Ana","status":"success","durationMs":200000,"output":{"approved":[{"ok":true}],"rejected":[]}},{"nodeName":"Tell nobody","status":"skipped"}]}`
	failedRun = `{"id":"e2","workflowId":"w1","workflowName":"Daily report","status":"error","mode":"schedule","error":"step \"Get the rate\": no answer","createdAt":"2026-12-01T12:00:00Z","startedAt":"2026-12-01T12:00:00Z","finishedAt":"2026-12-01T12:00:00.340Z","nodeRuns":[{"nodeName":"Get the rate","status":"error","error":"no answer","durationMs":340},{"nodeName":"Send it","status":"canceled"}]}`
)

func TestExecutions(t *testing.T) {
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/executions": "[" + startedRun + "," + failedRun + `,{"id":"e3","status":"queued","mode":"webhook","createdAt":"2026-12-01T12:00:00Z"}]`,
		"GET ws/executions/e1": endedRun, "GET ws/executions/e2": failedRun, "GET ws/executions/e9": refusing(404, "no execution has this id"),
		"POST ws/executions/e1/stop": `{"stopped":true}`, "POST ws/executions/e2/stop": `{"stopped":false}`}
	srv := play(t, answers)
	out, _, err := run(t, "execution")
	if text := flat(out); err != nil || !strings.HasPrefix(text, "ID WORKFLOW STATUS STARTED BY WHEN TOOK e1 Daily report running manual 2026-12-02 ") || !strings.HasSuffix(text, " e2 Daily report error schedule 2026-12-01 340ms e3 - queued webhook 2026-12-01 -") {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	for args, want := range map[string]string{
		"list --limit 5": "limit=5", "--failed": "limit=20&status=error", "--failed --status error": "limit=20&status=error", "--status waiting": "limit=20&status=waiting",
		`--workflow "daily report" -o json`: "limit=20&workflowId=w1",
	} {
		if _, _, err := run(t, append([]string{"execution"}, shellWords(args)...)...); err != nil {
			t.Errorf("execution %s: %v", args, err)
		}
		if got := srv.took(); got[len(got)-1] != "GET ws/executions?"+want {
			t.Errorf("execution %s asked %v", args, got)
		}
	}

	// Each step in a line; one step whole; and all of them whole.
	out, _, err = run(t, "execution", "logs", "e1")
	want := `Execution e1: success (started by manual, 2026-12-02, took 3m20s)
  ok   By hand                             3ms  1 item
  ok   Get the rate                       1.5s  2 items
  ok   Ask Ana                           3m20s  1 item
  skip Tell nobody                         0ms  0 items

A step whole: capiflow execution logs e1 --step NAME
`
	if err != nil || out != want {
		t.Errorf("logs: %v\n%s\nwant\n%s", err, out, want)
	}
	out, _, err = run(t, "execution", "logs", "e2")
	if err != nil || !strings.Contains(out, "took 340ms)\nError: step \"Get the rate\": no answer\n  FAIL Get the rate                      340ms  0 items\n         no answer\n  stop Send it ") {
		t.Errorf("logs of one that failed: %v\n%s", err, out)
	}
	out, _, err = run(t, "execution", "logs", "e1", "--step", "get the rate")
	if err != nil || !strings.Contains(out, "\n== Get the rate (success, 1.5s)\nlog ") || !strings.Contains(out, " asked the bank\nInput:\n  [\n    {\n      \"day\": \"2026-12-02\"\n") || !strings.Contains(out, "Output (main):\n") || strings.Contains(out, "Ask Ana") || strings.Contains(out, "A step whole") {
		t.Errorf("one step: %v\n%s", err, out)
	}
	if out, _, err := run(t, "execution", "logs", "e1", "--step", "Nope"); err != nil || !strings.HasSuffix(out, "No step named \"Nope\" ran in this execution.\n") {
		t.Errorf("a step that did not run: %v\n%s", err, out)
	}
	if out, _, err := run(t, "execution", "show", "e2"); err != nil || !strings.Contains(out, "\n== Get the rate (error, 340ms)\nError: no answer\nInput:\n  null\n") {
		t.Errorf("show: %v\n%s", err, out)
	}
	for _, args := range [][]string{{"show", "e1"}, {"logs", "e1"}, {"logs", "e1", "-f"}} {
		out, errOut, err := run(t, append(append([]string{"execution"}, args...), "-o", "json")...)
		var ex execution
		if err != nil || json.Unmarshal([]byte(out), &ex) != nil || len(ex.NodeRuns) != 4 || errOut != "" {
			t.Errorf("%v for programs: %v %q\n%s", args, err, errOut, out)
		}
	}
	if out, _, err := run(t, "execution", "stop", "e1"); err != nil || out != "Stopped execution e1.\n" {
		t.Errorf("stop: %v %q", err, out)
	}
	if out, _, err := run(t, "execution", "stop", "e2"); err != nil || out != "The execution was not running.\n" {
		t.Errorf("stop one that ended: %v %q", err, out)
	}
	checkRefusals(t, "execution", map[string]string{"--status late": `no execution is "late": --status takes queued, running, waiting, success, error, canceled`, "--failed --status running": "use --failed or --status, not both",
		"--workflow Nope": `no workflow named "Nope"`, "show e9": "no execution has this id", "logs e9": "no execution has this id", "logs e9 -f": "no execution has this id"})
	checkBroken(t, answers, "execution", map[string]string{"": "GET ws/executions", "stop e1": "POST ws/executions/e1/stop"})
}

// A long result is cut on the screen, and says where all of it is.
func TestLongItemsAreCut(t *testing.T) {
	out := printed(t, func() { printItems([]domain.Item{{"text": strings.Repeat("é", mostShown)}}) })
	if len(out) > mostShown+100 || !strings.HasSuffix(out, "\n  ... (cut; -o json has all of it)\n") || strings.Contains(out, "\uFFFD") {
		t.Errorf("%d characters, ending in %q", len(out), out[len(out)-60:])
	}
}

// An execution is followed until it ends: each step is told once, and the one
// that waits says how it is answered.
func TestFollowAnExecution(t *testing.T) {
	quickly(t)
	play(t, map[string]string{"GET ws/executions/e1": strings.Join([]string{startedRun, startedRun, waitingRun, waitingRun, endedRun}, "\n"),
		"GET ws/waits": `[{"id":"x9","executionId":"e1","nodeName":"Other","kind":"time"},{"id":"x1","executionId":"e1","nodeName":"Ask Ana","kind":"approval"}]`})
	out, errOut, err := run(t, "execution", "logs", "e1", "-f")
	want := `  ok   By hand                             3ms  1 item
  ok   Get the rate                       1.5s  2 items
  wait Ask Ana                          waits for a person: capiflow execution wait approve x1 (or reject)
  ok   Ask Ana                           3m20s  1 item
  skip Tell nobody                         0ms  0 items
Execution e1: success, took 3m20s
`
	if err != nil || out != "" || errOut != want {
		t.Errorf("%v %q\n%s\nwant\n%s", err, out, errOut, want)
	}
	// One step whole, once it ended.
	if out, _, err := run(t, "execution", "logs", "e1", "-f", "--step", "Ask Ana"); err != nil || !strings.Contains(out, "\n== Ask Ana (success, 3m20s)\n") {
		t.Errorf("one step: %v\n%s", err, out)
	}
}

func TestRunAWorkflow(t *testing.T) {
	quickly(t)
	answers := map[string]string{"GET ws/workflows": twoFlows, "POST ws/workflows/w1/run": `{"executionId":"e1"}`, "GET ws/executions/e1": endedRun, "GET ws/waits": `[]`}
	srv := play(t, answers)
	out, errOut, err := run(t, "workflow", "run", "daily report", "--data", `{"day": "2026-12-02"}`, "--from", "Get the rate", "--up-to", "Ask Ana")
	if err != nil || out != "[\n  {\n    \"ok\": true\n  }\n]\n" || !strings.Contains(errOut, "\nRunning \"Daily report\" (execution e1)\n  ok   By hand") || !strings.HasSuffix(errOut, "\nExecution e1: success, took 3m20s\nResult of \"Ask Ana\":\n") {
		t.Errorf("run: %v\n%s\n%s", err, out, errOut)
	}
	if got := srv.sent(t, "POST ws/workflows/w1/run"); !reflect.DeepEqual(got, map[string]any{"triggerData": map[string]any{"day": "2026-12-02"}, "startNode": "Get the rate", "upTo": "Ask Ana"}) {
		t.Errorf("it sent %v", got)
	}
	if out, _, err := run(t, "workflow", "run", "Daily report", "--no-wait"); err != nil || out != "e1\n" {
		t.Errorf("--no-wait: %v %q", err, out)
	}
	if got := srv.sent(t, "POST ws/workflows/w1/run"); len(got) != 0 {
		t.Errorf("it sent %v", got)
	}
	typeIn(t, `{"n": 1}`)
	if out, _, err := run(t, "workflow", "run", "Daily report", "--data-file", "-", "-o", "yaml"); err != nil || !strings.HasPrefix(out, "createdAt: ") {
		t.Errorf("--data-file: %v\n%s", err, out)
	}
	if got := srv.sent(t, "POST ws/workflows/w1/run"); !reflect.DeepEqual(got["triggerData"], map[string]any{"n": 1.0}) {
		t.Errorf("it sent %v", got)
	}
	checkRefusals(t, "workflow run", map[string]string{`"Daily report" --data {} --data-file x`: "use --data or --data-file, not both", `"Daily report" --data [1]`: "what the trigger receives must be a JSON object", `"Daily report" --data-file nowhere.json`: "nowhere.json", "Nope": `no workflow named "Nope"`})
	checkBroken(t, answers, "workflow run", map[string]string{`"Daily report"`: "POST ws/workflows/w1/run", `"daily report"`: "GET ws/executions/e1"})

	// One that fails makes the command fail.
	answers["GET ws/executions/e1"] = failedRun
	play(t, answers)
	for _, args := range [][]string{nil, {"-o", "json"}} {
		if _, _, err := run(t, append([]string{"workflow", "run", "Daily report"}, args...)...); err == nil || err.Error() != "the execution ended with error" {
			t.Errorf("one that fails %v: %v", args, err)
		}
	}
	// One that does not end in time goes on without the command.
	answers["GET ws/executions/e1"] = waitingRun
	play(t, answers)
	_, errOut, err = run(t, "workflow", "run", "Daily report", "--timeout", "30ms")
	if err == nil || err.Error() != "stopped waiting; it may still be running: capiflow execution logs e1 -f" || strings.Count(errOut, "  wait Ask Ana ") != 1 || !strings.Contains(errOut, "waits: capiflow execution wait --execution e1\n") {
		t.Errorf("one that waits: %v\n%s", err, errOut)
	}
}

// A check changes nothing: what it shows is what the run would change.
func TestCheckAWorkflow(t *testing.T) {
	quickly(t)
	plan := `{"id":"e1","status":"success","mode":"manual","check":true,"nodeRuns":[{"nodeName":"Read","status":"success","durationMs":2},{"nodeName":"Save","status":"success","check":"planned","output":{"main":[{"changed":true}]}},{"nodeName":"Send","status":"skipped","check":"skipped"},{"nodeName":"Same","status":"success","check":"planned","output":{"main":[{"changed":false}]}}],` +
		`"plan":[{"nodeName":"Save","status":"change","unchanged":2,"changes":[{"action":"add a row","target":"rates","detail":"usd 5.4"},{"action":"send"}]},{"nodeName":"Same","status":"none"},{"nodeName":"Send","status":"skipped"}]}`
	answers := map[string]string{"GET ws/workflows": twoFlows, "POST ws/workflows/w1/run": `{"executionId":"e1"}`, "GET ws/executions/e1": plan}
	srv := play(t, answers)
	out, errOut, err := run(t, "workflow", "run", "Daily report", "--check")
	want := `Save
  ~ add a row  rates  (usd 5.4)
  ~ send
  = 2 already as asked
Same
  = already as asked
Send
  ? not run: it changes things and cannot say what beforehand

Plan: 2 to change, 1 not checked.
`
	if err != nil || out != want || !strings.Contains(errOut, "  plan Save                             not done: a check changes nothing\n") || !strings.HasSuffix(errOut, "Check of execution e1: success. Nothing was changed.\n") {
		t.Errorf("%v\n%s\n%s", err, errOut, out)
	}
	if got := srv.sent(t, "POST ws/workflows/w1/run"); got["check"] != true {
		t.Errorf("it sent %v", got)
	}
	// A step that could not be checked fails the command.
	answers["GET ws/executions/e1"] = `{"id":"e1","status":"error","check":true,"error":"no answer","plan":[{"nodeName":"Save","status":"error","error":"no answer"}]}`
	play(t, answers)
	out, errOut, err = run(t, "workflow", "run", "Daily report", "--check")
	if err == nil || out != "Save\n  ! no answer\n\nPlan: 0 to change, 0 not checked.\n" || strings.Contains(errOut, "Error:") {
		t.Errorf("one that fails: %v\n%s\n%s", err, errOut, out)
	}
	answers["GET ws/executions/e1"] = `{"id":"e1","status":"error","check":true,"error":"no first step"}`
	play(t, answers)
	out, errOut, _ = run(t, "workflow", "run", "Daily report", "--check")
	if !strings.HasPrefix(out, "No step of this workflow changes anything.\n") || !strings.HasSuffix(errOut, "\nError: no first step\n") {
		t.Errorf("nothing checked:\n%s\n%s", errOut, out)
	}
}

// A step of a check run says what was not done instead of how long it took.
func TestStepOfACheckRun(t *testing.T) {
	changed := map[string][]domain.Item{"main": {{"changed": true}}}
	for _, c := range []struct {
		run  domain.NodeRun
		want string
	}{
		{domain.NodeRun{NodeName: "Send", Status: domain.StatusSkipped, Check: domain.CheckSkipped}, "skip Send not run: it cannot say what it would change"},
		{domain.NodeRun{NodeName: "Save", Status: domain.StatusSuccess, Check: domain.CheckPlanned, Output: changed}, "plan Save not done: a check changes nothing"},
		{domain.NodeRun{NodeName: "Save", Status: domain.StatusSuccess, Check: domain.CheckPlanned}, "ok Save 0ms 0 items"},
		{domain.NodeRun{NodeName: "Save", Status: domain.StatusError, Check: domain.CheckPlanned, Error: "no table", Output: changed}, "FAIL Save 0ms 1 item no table"},
		{domain.NodeRun{NodeName: "Read", Status: domain.StatusSuccess, DurationMs: 61500}, "ok Read 1m1.5s 0 items"},
		{domain.NodeRun{NodeName: "Read", Status: "running"}, "... Read 0ms 0 items"},
	} {
		if got := flat(stepLine(c.run)); got != c.want {
			t.Errorf("%q, want %q", got, c.want)
		}
	}
	out := printed(t, func() {
		printStep(domain.NodeRun{NodeName: "Send", Status: domain.StatusSkipped, Check: domain.CheckSkipped})
	})
	if !strings.HasPrefix(out, "\n== Send (not run: it cannot say what it would change)\n") {
		t.Errorf("the step whole: %q", out)
	}
}

func TestWaits(t *testing.T) {
	soon := time.Date(2027, 1, 2, 15, 4, 0, 0, time.Local)
	answers := map[string]string{"GET ws/workflows": twoFlows, "POST ws/waits/x1": "204 ", "POST ws/waits/x2": "204 ",
		"POST ws/waits/x8": refusing(409, "this was answered"), "POST ws/waits/x9": refusing(404, "no such wait"), "POST ws/waits/x7": refusing(403, "only members of the workspace"),
		"GET ws/waits": fmt.Sprintf(`[{"id":"x1","executionId":"e1","workflowId":"w1","nodeName":"Ask Ana","kind":"approval","info":{"message":"Pay\n R$ 1.200?"},"createdAt":"2026-12-02T12:00:00Z"},{"id":"x2","executionId":"e2","workflowId":"gone","nodeName":"Wait","kind":"webhook","createdAt":"2026-12-02T12:00:00Z"},{"id":"x3","executionId":"e3","workflowId":"w2","nodeName":"Until Monday","kind":"time","deadline":%q,"createdAt":"2026-12-02T12:00:00Z"}]`, soon.Format(time.RFC3339))}
	srv := play(t, answers)
	out, _, err := run(t, "execution", "wait")
	if err != nil || flat(out) != "ID KIND WORKFLOW STEP SINCE WAITS FOR EXECUTION x1 approval Daily report Ask Ana 2026-12-02 Pay R$ 1.200? e1 x2 webhook gone Wait 2026-12-02 a call e2 x3 time News Until Monday 2026-12-02 until 2027-01-02 15:04 e3" {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	if out, _, err := run(t, "execution", "wait", "--execution", "e1", "-o", "json"); err != nil || !strings.Contains(out, `"id": "x1"`) || srv.took()[0] != "GET ws/waits?execution=e1" {
		t.Errorf("of one execution: %v\n%s", err, out)
	}
	checkChanges(t, srv, "execution wait", []change{
		{`approve x1 -m "go ahead"`, "POST ws/waits/x1", map[string]any{"decision": "approved", "comment": "go ahead"}, "Sent.\n"},
		{"reject x1", "POST ws/waits/x1", map[string]any{"decision": "rejected", "comment": ""}, "Sent.\n"},
		{"resume x2 --data code=123 --data name=Ana", "POST ws/waits/x2", map[string]any{"data": map[string]any{"code": "123", "name": "Ana"}}, "Sent.\n"},
		{"resume x2", "POST ws/waits/x2", map[string]any{"data": map[string]any{}}, "Sent.\n"},
	})
	const gone = "no step with this id is waiting: it was answered, its time ran out or it was stopped (capiflow execution wait lists those that are)"
	checkRefusals(t, "execution wait", map[string]string{"approve x8": gone, "reject x9": gone, "approve x7": "only members of the workspace", "resume x2 --data code": `"code": use KEY=VALUE`})
	checkBroken(t, answers, "execution wait", map[string]string{"": "GET ws/waits", "list": "GET ws/workflows"})
	play(t, map[string]string{"GET ws/waits": "[]"})
	if out, _, err := run(t, "execution", "wait"); err != nil || out != "No run waits for anything.\n" {
		t.Errorf("none: %v %q", err, out)
	}

	for want, w := range map[string]wait{
		"waits for a person: capiflow execution wait approve x1 (or reject)":            {ID: "x1", Kind: "approval"},
		"waits for a call; to go on without it: capiflow execution wait resume x1":      {ID: "x1", Kind: "webhook"},
		"waits until 2027-01-02 15:04; to go on now: capiflow execution wait resume x1": {ID: "x1", Kind: "time", Deadline: &soon},
		"waits; to go on now: capiflow execution wait resume x1":                        {ID: "x1", Kind: "time"},
	} {
		if got := w.goesOn(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := (wait{Kind: "time"}).asks(); got != "-" {
		t.Errorf("a wait that says nothing asks %q", got)
	}
}
