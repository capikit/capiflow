package agent

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
)

// told is all that a model reads before the conversation, by where it is.
func told(t *testing.T) map[string]string {
	t.Helper()
	e := newWorkEnv(t)
	r, _ := e.run(domain.AgentAuto)
	r.wfID = "" // the workspace assistant: every tool
	out := map[string]string{"the prompt": r.system(), "the prompt of small models": compactPrompt, "the workspace prompt of small models": compactWorkspacePrompt}
	for _, tool := range r.tools() {
		schema, err := json.Marshal(tool.Schema)
		if err != nil {
			t.Fatal(err)
		}
		out["the tool "+tool.Name] = tool.Name + " " + tool.Description + " " + string(schema)
	}
	for _, role := range subRoles {
		out["the subagent "+role.ID] = role.system() + role.Brief
	}
	return out
}

// Containers belong to a capibox: nothing a model reads speaks of kinds of
// infrastructure, and it knows where to send who asks for a container.
func TestPromptsHoldNoContainers(t *testing.T) {
	old := regexp.MustCompile(`(?i)infra|quota|container/|NAME:PORT|secret:|app/SLUG|DNS|\bkind: |\b(?:job\.run|image\.build|container\.\w+|run\.\w+)\b`)
	texts := told(t)
	for where, text := range texts {
		if m := old.FindString(text); m != "" {
			t.Errorf("%s speaks of %q", where, m)
		}
	}
	for _, where := range []string{"the prompt", "the workspace prompt of small models"} {
		if !strings.Contains(texts[where], "capiflow runs no containers") || !strings.Contains(texts[where], "capibox") {
			t.Errorf("%s does not say where a container belongs", where)
		}
	}
	if !strings.Contains(texts["the prompt"], "trigger.schedule, http.request and a table step") {
		t.Error("the prompt does not say what needs no container")
	}
}

// A prompt that names a tool or a step that is not there sends the model to
// look for it.
func TestPromptsNameWhatThereIs(t *testing.T) {
	tools := (&run{}).allHandlers()
	reg := stepTypes()
	// Words in the same shape that are not tools: operations, columns.
	word := regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`)
	known := []string{"add_node", "update_node", "remove_node", "add_note", "update_note", "remove_note", "created_at", "updated_at", "lower_snake_case"}
	step := regexp.MustCompile(`\b(?:trigger|core|table|http|flow|email|ai|ssh|docker|git|files|capibox)\.[a-zA-Z]+\b`)
	for where, text := range told(t) {
		for _, w := range word.FindAllString(text, -1) {
			if tools[w] == nil && !slices.Contains(known, w) {
				t.Errorf("%s names the tool %s, which does not exist", where, w)
			}
		}
		for _, typ := range step.FindAllString(text, -1) {
			if _, ok := reg.Get(typ); !ok {
				t.Errorf("%s names the step %s, which does not exist", where, typ)
			}
		}
	}
	// A small model is told only of the tools it has.
	for text, has := range map[string]map[string]bool{compactPrompt: compactTools, compactWorkspacePrompt: compactWorkspaceTools} {
		for _, w := range word.FindAllString(text, -1) {
			if tools[w] != nil && !has[w] {
				t.Errorf("a compact prompt names %s, which it does not offer", w)
			}
		}
	}
	for _, role := range subRoles {
		for _, w := range role.Tools {
			if tools[w] == nil {
				t.Errorf("the subagent %s has the tool %s, which does not exist", role.ID, w)
			}
		}
	}
	live := map[string]bool{}
	for _, w := range liveTools {
		live[w] = true
	}
	for _, list := range []map[string]bool{live, workflowTools, openTools} {
		for w := range maps.Keys(list) {
			if tools[w] == nil {
				t.Errorf("the tool %s does not exist", w)
			}
		}
	}
}
