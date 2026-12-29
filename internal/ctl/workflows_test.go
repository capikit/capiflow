package ctl

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// twoFlows are the workflows of the played workspace: one that fails and one
// that was never published.
const twoFlows = `[{"id":"w1","name":"Daily report","projectId":"p1","folderId":"f2","description":"Sends the dollar rate","active":true,"publishedVersionId":"v2","nodeCount":3,"updatedAt":"2026-12-01T12:00:00Z","lastStatus":"error","lastRunAt":"2026-12-02T12:00:00Z",` +
	`"failing":{"runs":3,"executionId":"e1","error":"no answer from the server","nextTry":"2026-12-02T13:00:00Z"}},` +
	`{"id":"w2","name":"News","projectId":"p2","nodeCount":0,"updatedAt":"2026-12-01T12:00:00Z"}]`

const twoProjects = "[" + billing + `,{"id":"p2","name":"Old"}]`

// change is a command that changes something, what it sends and what it says.
type change struct {
	args string
	what string
	sent map[string]any
	out  string
}

// checkChanges runs each and compares what it sent and said.
func checkChanges(t *testing.T, srv *played, group string, list []change) {
	t.Helper()
	for _, c := range list {
		out, _, err := run(t, append(strings.Fields(group), shellWords(c.args)...)...)
		if err != nil || out != c.out {
			t.Errorf("capiflow %s %s: %q %v, want %q", group, c.args, out, err, c.out)
			continue
		}
		if got := srv.sent(t, c.what); !reflect.DeepEqual(got, c.sent) {
			t.Errorf("capiflow %s %s sent %v, want %v", group, c.args, got, c.sent)
		}
	}
}

// checkRefusals runs commands that must fail, each with the words it says.
func checkRefusals(t *testing.T, group string, list map[string]string) {
	t.Helper()
	for args, want := range list {
		if out, _, err := run(t, append(strings.Fields(group), shellWords(args)...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("capiflow %s %s: %v, want %s\n%s", group, args, err, want, out)
		}
	}
}

// checkBroken runs each command against a server that refuses the request
// named, and expects its words and nothing printed.
func checkBroken(t *testing.T, answers map[string]string, group string, list map[string]string) {
	t.Helper()
	for args, what := range list {
		srv := play(t, answers)
		srv.answers[what] = []string{refusing(500, "broken")}
		if out, _, err := run(t, append(strings.Fields(group), shellWords(args)...)...); err == nil || !strings.Contains(err.Error(), "broken") {
			t.Errorf("capiflow %s %s, with %s refused: %v\n%s", group, args, what, err, out)
		}
	}
}

func TestWorkflowListAndShow(t *testing.T) {
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/projects": twoProjects, "GET ws/projects/p1": inBilling, "GET ws/projects/p2": `{"project":{"id":"p2","name":"Old"}}`,
		"GET ws/workflows/w1": `{"id":"w1","name":"Daily report","graph":{"nodes":[{"id":"a","name":"Every morning","type":"trigger.schedule"},{"id":"b","name":"Get the rate","type":"http.request"},{"id":"c","name":"Send it","type":"email.send","disabled":true}]}}`,
		"GET ws/workflows/w2": `{"id":"w2","name":"News","graph":{}}`}
	srv := play(t, answers)
	out, _, err := run(t, "workflow")
	if text := flat(out); err != nil || !strings.HasPrefix(text, "NAME PROJECT STATE STEPS LAST RUN CHANGED Daily report Billing active 3 error 2026-12-02 (3 in a row), next try ") || !strings.HasSuffix(text, " 2026-12-01 News Old draft 0 - 2026-12-01") {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	if _, _, err := run(t, "workflow", "ls", "--project", "billing"); err != nil || !slices.Contains(srv.took(), "GET ws/workflows?projectId=p1") {
		t.Errorf("list of a project: %v", err)
	}
	if out, _, err := run(t, "workflow", "-o", "json"); err != nil || !strings.Contains(out, `"runs": 3`) || !slices.Equal(srv.took(), []string{"GET ws/workflows"}) {
		t.Errorf("list for programs: %v\n%s", err, out)
	}
	out, _, err = run(t, "workflow", "show", "daily report")
	if err != nil || !strings.HasPrefix(out, "Name:         Daily report\nId:           w1\nProject:      Billing/Reports/Daily\nDescription:  Sends the dollar rate\nState:        active\nChanged:      2026-12-01\nLast run:     error 2026-12-02 (3 in a row)") ||
		!strings.Contains(out, "\nFails with:   no answer from the server\n\nSteps:\n") || !strings.Contains(flat(out), "Every morning trigger.schedule Get the rate http.request Send it email.send (turned off) As a file: capiflow workflow export \"Daily report\"") {
		t.Errorf("show: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workflow", "show", "w2"); err != nil || !strings.Contains(out, "\nIt has no steps yet: ") || strings.Contains(out, "Fails with") {
		t.Errorf("show an empty one: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workflow", "show", "News", "-o", "yaml"); err != nil || !strings.HasPrefix(out, "graph: {}\nid: w2\n") {
		t.Errorf("show for programs: %v\n%s", err, out)
	}
	checkRefusals(t, "workflow", map[string]string{"show Nope": `no workflow named "Nope" (capiflow workflow lists them)`, "list --project Nope": `no project named "Nope"`})
	checkBroken(t, answers, "workflow", map[string]string{"": "GET ws/workflows", "list": "GET ws/projects", "show News": "GET ws/workflows/w2", "show News -o json": "GET ws/workflows/w2", "show w2": "GET ws/projects/p2"})

	for want, w := range map[string]workflow{
		"-":                                 {},
		"success, 2 failed checks for news": {},
	} {
		if strings.Contains(want, "checks") {
			at := w.UpdatedAt.AddDate(2025, 0, 0)
			w.LastStatus, w.LastRunAt, w.Failing = "success", &at, &failing{Runs: 2, Check: true}
			want = "success " + ago(at) + ", 2 failed checks for news"
		}
		if got := w.lastRun(); got != want {
			t.Errorf("last run %q, want %q", got, want)
		}
	}
}

func TestWorkflowChanges(t *testing.T) {
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/projects": twoProjects, "GET ws/projects/p1": inBilling, "GET ws/projects/p2": `{"project":{"id":"p2","name":"Old"},"folders":[{"id":"f7","name":"Attic"}]}`,
		"POST ws/workflows": `{"id":"w3","name":"Sync"}`, "PATCH ws/workflows/w1": `{"id":"w1","name":"Report"}`, "PATCH ws/workflows/w2": `{}`, "DELETE ws/workflows/w2": "204 ",
		"POST ws/workflows/w1/publish":  `{"version":{"id":"v3","number":3},"workflow":{"active":true,"publishedVersionId":"v3"}}`,
		"POST ws/workflows/w1/activate": `{}`, "POST ws/workflows/w1/versions/v1/restore": `{}`,
		"GET ws/workflows/w1/versions": `[{"id":"v2","number":2,"message":"at 8:00","createdAt":"2026-12-01T12:00:00Z","graph":{"nodes":[{"id":"a"},{"id":"b"}]}},{"id":"v1","number":1,"createdAt":"2026-11-01T12:00:00Z"}]`,
		"GET ws/workflows/w2/versions": `[]`}
	srv := play(t, answers)
	const w1, w2 = "PATCH ws/workflows/w1", "PATCH ws/workflows/w2"
	checkChanges(t, srv, "workflow", []change{
		{"create Sync", "POST ws/workflows", map[string]any{"name": "Sync", "description": "", "projectId": "", "folderId": ""}, "Created workflow \"Sync\" (w3).\n"},
		{"create Sync --project Billing --folder Reports/Daily --description x", "POST ws/workflows", map[string]any{"name": "Sync", "description": "x", "projectId": "p1", "folderId": "f2"}, "Created workflow \"Sync\" (w3).\n"},
		{"create Sync --folder Old", "POST ws/workflows", map[string]any{"name": "Sync", "description": "", "projectId": "p1", "folderId": "f3"}, "Created workflow \"Sync\" (w3).\n"},
		{`edit "Daily report" --name Report --description ""`, w1, map[string]any{"name": "Report", "description": ""}, "Updated workflow \"Report\".\n"},
		{`edit News --error-workflow "daily report"`, w2, map[string]any{"errorWorkflowId": "w1"}, "Updated workflow \"News\".\n"},
		{`edit News --error-workflow ""`, w2, map[string]any{"errorWorkflowId": ""}, "Updated workflow \"News\".\n"},
		{"move News --project Billing", w2, map[string]any{"projectId": "p1"}, "Moved workflow \"News\".\n"},
		{"move News --project Billing --folder Old", w2, map[string]any{"projectId": "p1", "folderId": "f3"}, "Moved workflow \"News\".\n"},
		{"move News --folder Attic", w2, map[string]any{"folderId": "f7"}, "Moved workflow \"News\".\n"},
		{"move News --root", w2, map[string]any{"folderId": ""}, "Moved workflow \"News\".\n"},
		{`publish "Daily report" -m "at 9:00"`, "POST ws/workflows/w1/publish", map[string]any{"message": "at 9:00", "activate": true}, "Published \"Daily report\" as version 3 (active).\n"},
		{`publish "Daily report" --no-activate`, "POST ws/workflows/w1/publish", map[string]any{"message": "", "activate": false}, "Published \"Daily report\" as version 3 (active).\n"},
		{`activate "Daily report"`, "POST ws/workflows/w1/activate", map[string]any{"active": true}, "Workflow \"Daily report\" is active.\n"},
		{`unpublish "Daily report"`, "POST ws/workflows/w1/activate", map[string]any{"active": false}, "Workflow \"Daily report\" is inactive.\n"},
		{`restore "Daily report" 1`, "POST ws/workflows/w1/versions/v1/restore", map[string]any{}, "The draft of \"Daily report\" is again version 1. Its triggers run it once you publish it: capiflow workflow publish \"Daily report\"\n"},
	})
	if out, _, err := run(t, "workflow", "versions", "Daily report"); err != nil || flat(out) != "VERSION STEPS PUBLISHED MESSAGE * 2 2 2026-12-01 at 8:00 1 0 2026-11-01 -" {
		t.Errorf("versions: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workflow", "versions", "News"); err != nil || out != "\"News\" was not published yet: capiflow workflow publish News\n" {
		t.Errorf("no versions: %v %q", err, out)
	}
	if out, _, err := run(t, "workflow", "versions", "News", "-o", "json"); err != nil || out != "[]\n" {
		t.Errorf("no versions, for programs: %v %q", err, out)
	}
	atTerminal(t, "News", "no")
	if out, errOut, err := run(t, "workflow", "delete", "News"); err != nil || out != "Deleted workflow \"News\".\n" || !strings.Contains(errOut, `This deletes the workflow "News" for good.`) {
		t.Errorf("delete: %v %q %q", err, out, errOut)
	}
	srv.took()
	checkRefusals(t, "workflow", map[string]string{
		"delete News":                                "nothing was deleted",
		"edit News":                                  "nothing to change: use --name",
		"edit News --error-workflow Nope":            `no workflow named "Nope"`,
		"move News":                                  "say where: --project, --folder or --root",
		"move News --root --folder Attic":            "use --folder or --root, not both",
		"move News --folder Reports":                 `no folder "Reports" in the project Old`,
		"move News --project Nope":                   `no project named "Nope"`,
		`restore "Daily report" 7`:                   `"Daily report" has no version 7`,
		"create x --project Nope":                    `no project named "Nope"`,
		"publish Nope":                               `no workflow named "Nope"`,
		"activate Nope":                              `no workflow named "Nope"`,
		"versions Nope":                              `no workflow named "Nope"`,
		"restore Nope 1":                             `no workflow named "Nope"`,
		"resources Nope":                             `no workflow named "Nope"`,
		"delete Nope":                                `no workflow named "Nope"`,
		"edit Nope --name x":                         `no workflow named "Nope"`,
		"move Nope --root":                           `no workflow named "Nope"`,
		"create x --folder Garden":                   `no folder "Garden" in the project Billing`,
		"move News --project Billing --folder Attic": `no folder "Attic" in the project Billing`,
	})
	for _, got := range srv.took() {
		if !strings.HasPrefix(got, "GET ") {
			t.Errorf("it did %s anyway", got)
		}
	}
	checkBroken(t, answers, "workflow", map[string]string{"create x": "POST ws/workflows", "edit News --name x": w2, `publish "Daily report"`: "POST ws/workflows/w1/publish", `activate "Daily report"`: "POST ws/workflows/w1/activate",
		`versions "Daily report"`: "GET ws/workflows/w1/versions", `restore "Daily report" 1`: "POST ws/workflows/w1/versions/v1/restore", `restore "Daily report" 2`: "GET ws/workflows/w1/versions", "delete News --yes": "DELETE ws/workflows/w2"})
}

func TestWorkflowResources(t *testing.T) {
	answers := map[string]string{"GET ws/workflows": twoFlows, "GET ws/workflows/w2/resources": `{"tables":[],"apps":[]}`,
		"GET ws/workflows/w1/resources": `{"tables":[{"kind":"table","name":"rates","exists":true,"rows":1,"via":["step"],"steps":["Keep it","Read it"]},{"kind":"table","name":"gone","via":["step"]}],"apps":[{"kind":"app","name":"Quotes","exists":true,"state":"public","via":["app","assistant"]}]}`}
	play(t, answers)
	if out, _, err := run(t, "workflow", "resources", "Daily report"); err != nil || flat(out) != "KIND NAME STATE HOW table rates 1 row step: Keep it, Read it table gone MISSING step app Quotes public app, assistant" {
		t.Errorf("%v\n%s", err, out)
	}
	if out, _, err := run(t, "workflow", "resources", "News"); err != nil || out != "\"News\" works with no table or app.\n" {
		t.Errorf("none: %v %q", err, out)
	}
	out, _, err := run(t, "workflow", "resources", "Daily report", "-o", "json")
	var got struct{ Tables, Apps []usedThing }
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got.Tables) != 2 || len(got.Apps) != 1 {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	checkBroken(t, answers, "workflow", map[string]string{"resources News": "GET ws/workflows/w2/resources"})
}
