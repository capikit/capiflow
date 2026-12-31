package agent

import (
	"testing"

	"github.com/capikit/assistant"
	"github.com/capikit/assistant/llm"
)

func TestCompactTools(t *testing.T) {
	r := &run{wfID: "wf"} // a workflow's assistant: every tool
	got := compactToolList(r.tools(), compactTools)
	if len(got) != len(compactTools) {
		t.Fatalf("got %d compact tools, want %d (a name in compactTools does not exist?)", len(got), len(compactTools))
	}
	if assistant.Size([]llm.Message{{Parts: []llm.Part{{Text: compactPrompt}}}}) > 2500 {
		t.Fatal("compact prompt grew too large for small models")
	}
}

// Every tool a compact run names exists, and what is sent before the
// conversation leaves room in the smallest plan we know (8000 tokens a
// minute): the workspace assistant's full request does not fit one.
func TestCompactRunFits(t *testing.T) {
	for wf, keep := range map[string]map[string]bool{"": compactWorkspaceTools, "wf": compactTools} {
		r := &run{a: &Agent{}, wfID: wf}
		p := assistant.Plan{System: r.system(), Tools: r.tools(), MaxOut: 64000}
		p.Short = compactRun(p.Tools)
		full := len(p.System) + assistant.ToolsSize(p.Tools)
		p.Fit(8000)
		if len(p.Tools) != len(keep) {
			t.Errorf("wf=%q: %d tools of the %d named", wf, len(p.Tools), len(keep))
		}
		fixed := len(p.System) + assistant.ToolsSize(p.Tools)
		t.Logf("wf=%q: %d characters, compact %d", wf, full, fixed)
		if left := (p.Small-p.MaxOut)*3 - fixed; fixed > 12500 || left < 5000 {
			t.Errorf("wf=%q: %d characters before the conversation, %d left for it", wf, fixed, left)
		}
	}
}
