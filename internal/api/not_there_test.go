package api

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

// A check run changes nothing, and says so of each step that would have.
func TestCheckRunNamesWhatDidNotRun(t *testing.T) {
	f := ctlServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.api.Engine.Start(ctx)
	file := `workflow: Tell the team
steps:
  - name: Start
    type: trigger.manual
  - name: Tell them
    type: http.request
    with:
      method: POST
      url: https://api.example.com/messages
`
	ctlIn(t, file, "apply", "-f", "-")
	out := ctlOK(t, "workflow", "run", "Tell the team", "--check")
	step := regexp.MustCompile(`(?m)^  plan Tell them +not done: a check changes nothing$`)
	if !step.MatchString(out) || strings.Contains(out, "ok   Tell them") {
		t.Errorf("the step that would change something:\n%s", out)
	}
	if !regexp.MustCompile(`(?m)^  ok   Start `).MatchString(out) {
		t.Errorf("the step that ran:\n%s", out)
	}
	id := regexp.MustCompile(`Check of execution (\S+):`).FindStringSubmatch(out)
	if id == nil {
		t.Fatalf("no run in:\n%s", out)
	}
	if out := ctlOK(t, "execution", "logs", id[1]); !step.MatchString(out) {
		t.Errorf("its steps afterwards:\n%s", out)
	}
	has(t, ctlOK(t, "execution", "logs", id[1], "--step", "Tell them"), "== Tell them (not done: a check changes nothing)")

	// A step that fails is told once, by the plan.
	ctlIn(t, strings.Replace(strings.Replace(file, "Tell the team", "Tell nobody", 1), "https://api.example.com/messages", "not-an-address", 1), "apply", "-f", "-")
	out, err := ctlCLI(t, "", "workflow", "run", "Tell nobody", "--check")
	if err == nil {
		t.Fatalf("a step without an address passed:\n%s", out)
	}
	if n := strings.Count(out, "not-an-address"); n != 1 || !regexp.MustCompile(`(?m)^Tell them\n  ! `).MatchString(out) {
		t.Errorf("the error is written %d times:\n%s", n, out)
	}
}
