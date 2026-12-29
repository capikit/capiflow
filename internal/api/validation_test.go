package api

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
)

// apply --strict refuses a file with an unknown setting, and publishing
// refuses a draft whose JavaScript does not parse, however it was saved.
func TestApplyStrictAndPublishChecks(t *testing.T) {
	f := ctlServer(t)
	token := os.Getenv("CAPIFLOW_TOKEN")
	base := f.server + "/api/v1/workspaces/" + f.ws

	typo := "workflow: Typo\nsteps:\n  - name: Start\n    type: trigger.manual\n  - name: S\n    type: core.set\n    with:\n      typo: true\n"
	if code, body, _ := doReq(t, "POST", base+"/workflows/apply?strict=1&dry_run=1", token, strings.NewReader(typo)); code != http.StatusUnprocessableEntity {
		t.Fatalf("strict dry run: %d %s", code, body)
	}
	if code, body, _ := doReq(t, "POST", base+"/workflows/apply?strict=1&publish=1", token, strings.NewReader(typo)); code != http.StatusUnprocessableEntity {
		t.Fatalf("strict publish: %d %s", code, body)
	}
	if code, body, _ := doReq(t, "POST", base+"/workflows/apply", token, strings.NewReader(typo)); code != http.StatusCreated {
		t.Fatalf("without strict a warning is not fatal: %d %s", code, body)
	}

	bad := "workflow: BadJS\nsteps:\n  - name: Start\n    type: trigger.manual\n  - name: Code\n    type: core.code\n    with:\n      code: \"return !!!\"\n"
	if code, body, _ := doReq(t, "POST", base+"/workflows/apply", token, strings.NewReader(bad)); code != http.StatusUnprocessableEntity || !strings.Contains(body, "syntax") {
		t.Fatalf("bad JavaScript applied: %d %s", code, body)
	}

	// Saved from the editor (no file): publishing still checks it.
	good := strings.Replace(bad, "return !!!", "return items", 1)
	code, body, _ := doReq(t, "POST", base+"/workflows/apply", token, strings.NewReader(good))
	if code != http.StatusCreated {
		t.Fatalf("apply: %d %s", code, body)
	}
	var res struct {
		Workflow domain.Workflow `json:"workflow"`
	}
	_ = json.Unmarshal([]byte(body), &res)
	wf := mustWorkflow(t, f, res.Workflow.ID)
	for i := range wf.Graph.Nodes {
		if wf.Graph.Nodes[i].Type == "core.code" {
			wf.Graph.Nodes[i].Params["code"] = "return !!!"
		}
	}
	b, _ := json.Marshal(map[string]any{"revision": wf.Revision, "graph": wf.Graph})
	if code, body, _ := doReq(t, "PUT", base+"/workflows/"+wf.ID+"/graph", token, strings.NewReader(string(b))); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, body)
	}
	if code, body, _ := doReq(t, "POST", base+"/workflows/"+wf.ID+"/publish", token, strings.NewReader(`{}`)); code < 400 || !strings.Contains(body, "syntax") {
		t.Fatalf("publish with bad JavaScript: %d %s", code, body)
	}
}

// A workflow of the days when steps made containers says, at its line, where
// that is done now.
func TestApplySaysWhereContainersAre(t *testing.T) {
	f := ctlServer(t)
	file := "workflow: Shop\nsteps:\n  - name: Start\n    type: trigger.manual\n  - name: Site\n    type: infra.container\n    with:\n      resource: |\n        name: site\n        image: nginx:1\n"
	code, body, _ := doReq(t, "POST", f.server+"/api/v1/workspaces/"+f.ws+"/workflows/apply?strict=1&dry_run=1", os.Getenv("CAPIFLOW_TOKEN"), strings.NewReader(file))
	var out struct {
		Problems []struct {
			Line    int
			Step    string
			Message string
		}
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || code != http.StatusUnprocessableEntity || len(out.Problems) != 1 {
		t.Fatalf("%d %s", code, body)
	}
	if p := out.Problems[0]; p.Line != 5 || p.Step != "Site" || !strings.Contains(p.Message, "belongs to a capibox") || !strings.Contains(p.Message, "files.apply") {
		t.Errorf("%+v", p)
	}
}
