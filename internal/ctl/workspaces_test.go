package ctl

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const twoWorkspaces = `[{"id":"` + testWorkspace + `","name":"Shop","role":"owner"},{"id":"ws2","name":"Back office","role":"editor"}]`

// signedIn saves a login of the server played, in the workspace Shop, so what
// a command remembers can be read back.
func signedIn(t *testing.T) {
	t.Helper()
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAPIFLOW_SERVER", "")
	t.Setenv("CAPIFLOW_TOKEN", "")
	t.Setenv("CAPIFLOW_WORKSPACE", "")
	if _, err := Save(Settings{Server: s.Server, Token: "lf_ok", Workspace: testWorkspace, WorkspaceName: "Shop", Context: "prod"}); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaces(t *testing.T) {
	srv := play(t, map[string]string{"GET /workspaces": twoWorkspaces, "POST /workspaces": `{"id":"ws3","name":"New shop"}`,
		"GET ws":              `{"id":"` + testWorkspace + `","name":"Shop","role":"owner","contents":{"projects":1,"members":2,"workflows":3,"active":2,"tables":1,"rows":40,"connections":1,"providers":2,"pictures":1,"manifests":1}}`,
		"GET /workspaces/ws2": `{"id":"ws2","name":"Back office","role":"editor","contents":{"projects":1,"members":1}}`})
	signedIn(t)
	if out, _, err := run(t, "workspace"); err != nil || flat(out) != "NAME ROLE ID * Shop owner "+testWorkspace+" Back office editor ws2" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "-o", "json"); err != nil || !strings.Contains(out, `"name": "Back office"`) {
		t.Errorf("list for programs: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "show"); err != nil || out != "Workspace: Shop ("+testWorkspace+")\nYour role: owner\nMembers:   2\nProjects:  1\nHolds:     3 workflows (2 on), 1 table (40 rows), 1 connection, 2 AI providers, 1 picture\nKept by:   1 file of the server's manifests folder\n" {
		t.Errorf("show: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "show", "back office"); err != nil || !strings.Contains(out, "Holds:     nothing yet\n") || strings.Contains(out, "Kept by") {
		t.Errorf("show another: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "show", "-o", "yaml"); err != nil || !strings.Contains(out, "contents:\n    active: 2\n") {
		t.Errorf("show for programs: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "create", "New shop"); err != nil || out != "Created workspace \"New shop\" (ws3). Switch to it with: capiflow use \"New shop\"\n" {
		t.Errorf("create: %v %q", err, out)
	}
	if got := srv.sent(t, "POST /workspaces"); !reflect.DeepEqual(got, map[string]any{"name": "New shop"}) {
		t.Errorf("create sent %v", got)
	}
	if _, _, err := run(t, "workspace", "show", "Garden"); err == nil || err.Error() != `no workspace named "Garden" in prod (yours: Shop, Back office)` {
		t.Errorf("one that is not there: %v", err)
	}
}

// A new name goes to the logins saved here too; leaving the workspace in use
// says how to go on.
func TestWorkspaceEditAndLeave(t *testing.T) {
	srv := play(t, map[string]string{"GET /workspaces": twoWorkspaces, "PATCH ws": `{"id":"` + testWorkspace + `","name":"Shop and bakery","role":"owner"}`,
		"POST ws/leave": `{}`, "POST /workspaces/ws2/leave": `{}`})
	signedIn(t)
	if out, _, err := run(t, "workspace", "edit", "Shop", "--name", "Shop and bakery"); err != nil || out != "The workspace Shop is now called Shop and bakery.\n" {
		t.Errorf("edit: %v %q", err, out)
	}
	if got := srv.sent(t, "PATCH ws"); !reflect.DeepEqual(got, map[string]any{"name": "Shop and bakery"}) {
		t.Errorf("edit sent %v", got)
	}
	if s, err := Load(); err != nil || s.WorkspaceName != "Shop and bakery" || s.Workspace != testWorkspace {
		t.Errorf("remembered %+v, %v", s, err)
	}
	if _, _, err := run(t, "workspace", "edit", "Shop"); err == nil || err.Error() != "nothing to change: use --name" {
		t.Errorf("nothing to change: %v", err)
	}

	srv.took()
	atTerminal(t, "n", "y", "yes")
	if _, errOut, err := run(t, "workspace", "leave", "Back office"); err == nil || !strings.Contains(errOut, "You will no longer see the workspace Back office. Leave it?") {
		t.Errorf("not confirmed: %v %q", err, errOut)
	}
	if got := srv.took(); slices.Contains(got, "POST /workspaces/ws2/leave") {
		t.Error("it left anyway")
	}
	if out, _, err := run(t, "workspace", "leave", "Back office"); err != nil || out != "You left the workspace Back office.\n" {
		t.Errorf("leave another: %v %q", err, out)
	}
	if s, _ := Load(); s.Workspace != testWorkspace {
		t.Errorf("the one in use was forgotten: %+v", s)
	}
	srv.answers["GET /workspaces"] = []string{twoWorkspaces, `[{"id":"ws2","name":"Back office","role":"editor"}]`}
	if out, _, err := run(t, "workspace", "leave", "Shop"); err != nil || out != "You left the workspace Shop.\nIt was the one in use. Choose another with: capiflow use \"Back office\" (yours: Back office)\n" {
		t.Errorf("leave the one in use: %v %q", err, out)
	}
	if s, _ := Load(); s.Workspace != "" || s.WorkspaceName != "" {
		t.Errorf("still in use: %+v", s)
	}
	srv.answers["GET /workspaces"] = []string{twoWorkspaces, twoWorkspaces, "[]"} // the first tells which one --workspace is
	if out, _, err := run(t, "workspace", "leave", "Shop", "--yes", "--workspace", "Shop"); err != nil || !strings.HasSuffix(out, "You are in no workspace now. Create one with: capiflow workspace create NAME\n") {
		t.Errorf("leave the last one: %v %q", err, out)
	}
	if _, _, err := run(t, "workspace", "show", "Shop"); err == nil || err.Error() != `no workspace named "Shop" in prod (yours: none)` {
		t.Errorf("in none: %v", err)
	}
}

func TestMembers(t *testing.T) {
	const ana = "u-ana"
	srv := play(t, map[string]string{"GET ws/members": `[{"userId":"u-ana","role":"editor","user":{"name":"Ana","email":"ana@example.com"}},{"userId":"u-gone","role":"viewer"}]`,
		"POST ws/members": `{}`, "PATCH ws/members/" + ana: `{}`, "POST ws/owner": `{}`, "DELETE ws/members/" + ana: `{}`})
	if out, _, err := run(t, "workspace", "member"); err != nil || flat(out) != "EMAIL NAME ROLE SINCE ana@example.com Ana editor - u-gone - viewer -" {
		t.Errorf("list: %v\n%s", err, out)
	}
	atTerminal(t, "y", "ana@example.com", "no", "n")
	for _, c := range []struct {
		args  []string
		asked string
		sent  map[string]any
		out   string
	}{
		{[]string{"add", "office@example.com", "--role", "viewer"}, "POST ws/members", map[string]any{"email": "office@example.com", "role": "viewer"}, "Added office@example.com as viewer.\n"},
		{[]string{"edit", "Ana", "--role", "admin"}, "PATCH ws/members/" + ana, map[string]any{"role": "admin"}, "Ana is now admin.\n"},
		{[]string{"edit", "ANA@example.com", "--role", "owner"}, "POST ws/owner", map[string]any{"userId": ana}, "ANA@example.com now owns the workspace Shop; you are an admin of it.\n"},
	} {
		out, _, err := run(t, append([]string{"workspace", "member"}, c.args...)...)
		if err != nil || out != c.out || !reflect.DeepEqual(srv.sent(t, c.asked), c.sent) {
			t.Errorf("%v: %q %v, sent %v", c.args, out, err, srv.sent(t, c.asked))
		}
	}
	if out, _, err := run(t, "workspace", "member", "delete", "ana@example.com"); err != nil || out != "Removed ana@example.com from the workspace.\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	srv.took()
	for want, args := range map[string][]string{
		"nothing was deleted":   {"delete", "ana@example.com"},
		`no member "nobody"`:    {"delete", "nobody"},
		`no member "somebody"`:  {"edit", "somebody", "--role", "viewer"},
		"nothing to change: us": {"edit", "ana@example.com"},
	} {
		if _, _, err := run(t, append([]string{"workspace", "member"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", args, err)
		}
	}
	if _, _, err := run(t, "workspace", "member", "edit", "ana@example.com", "--role", "owner"); err == nil {
		t.Error("passed on without a yes")
	}
	for _, got := range srv.took() {
		if got != "GET ws/members" {
			t.Errorf("it did %s anyway", got)
		}
	}
}

const billing = `{"id":"p1","name":"Billing","description":"Invoices","workflows":2,"tables":1,"apps":1,"folders":3,"updatedAt":"2026-12-01T12:00:00Z"}`

// inBilling is the whole project, with a folder that only holds another one.
const inBilling = `{"project":{"id":"p1","name":"Billing","updatedAt":"2026-12-01T12:00:00Z"},"folders":[{"id":"f1","name":"Reports"},{"id":"f2","name":"Daily","parentId":"f1"},{"id":"f3","name":"Old"}],` +
	`"workflows":[{"id":"w1","name":"Daily report","active":true,"publishedVersionId":"v2","folderId":"f2"},{"id":"w2","name":"Reminders"}]}`

func TestProjectCommands(t *testing.T) {
	srv := play(t, map[string]string{"GET ws/projects": "[" + billing + `,{"id":"p2","name":"Old"}]`, "POST ws/projects": `{"id":"p3","name":"Site"}`,
		"PATCH ws/projects/p1": `{"id":"p1","name":"Finance"}`, "DELETE ws/projects/p2": `{}`,
		"GET ws/projects/p1": inBilling, "GET ws/projects/p2": `{"project":{"id":"p2","name":"Old"}}`,
		"GET ws/tables": `[{"name":"invoices","rows":12,"folderId":"f1"}]` + "\n" + `[{"name":"invoices","rows":12,"folderId":"f1"}]` + "\n[]",
		"GET ws/apps":   `[{"id":"a1","name":"Prices","access":"public"}]` + "\n" + `[{"id":"a1","name":"Prices","access":"public"}]` + "\n[]"})
	if out, _, err := run(t, "workspace", "project"); err != nil || flat(out) != "NAME HAS DESCRIPTION CHANGED Billing 2 workflows, 1 table, 1 app, 3 folders Invoices 2026-12-01 Old - - -" {
		t.Errorf("list: %v\n%s", err, out)
	}
	out, _, err := run(t, "workspace", "project", "show", "billing")
	if err != nil || !strings.HasPrefix(out, "Project:     Billing (p1)\nDescription: Invoices\nChanged:     2026-12-01\n\n") ||
		!strings.HasSuffix(flat(out), "KIND NAME FOLDER STATE workflow Daily report Reports/Daily active workflow Reminders - draft table invoices Reports 12 rows app Prices - public folder Old - nothing directly in it") {
		t.Errorf("show: %v\n%s", err, out)
	}
	if got := srv.took(); !slices.Equal(got, []string{"GET ws/projects", "GET ws/projects", "GET ws/projects/p1", "GET ws/tables?project=p1", "GET ws/apps?project=p1"}) {
		t.Errorf("show asked %v", got)
	}
	if out, _, err := run(t, "workspace", "project", "show", "Billing", "-o", "json"); err != nil || !strings.Contains(out, `"folders": [`) || !strings.Contains(out, `"tables": [`) || !strings.Contains(out, `"access": "public"`) {
		t.Errorf("show for programs: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "project", "show", "Old"); err != nil || !strings.HasSuffix(out, "\nNothing is in it yet.\n") {
		t.Errorf("show an empty one: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "project", "create", "Site", "--description", "The web site"); err != nil || out != "Created project \"Site\" (p3).\n" ||
		!reflect.DeepEqual(srv.sent(t, "POST ws/projects"), map[string]any{"name": "Site", "description": "The web site"}) {
		t.Errorf("create: %v %q", err, out)
	}
	if out, _, err := run(t, "workspace", "project", "edit", "Billing", "--name", "Finance", "--description", ""); err != nil || out != "Updated project \"Finance\".\n" ||
		!reflect.DeepEqual(srv.sent(t, "PATCH ws/projects/p1"), map[string]any{"name": "Finance", "description": ""}) {
		t.Errorf("edit: %v %q", err, out)
	}
	atTerminal(t, "Old")
	if out, errOut, err := run(t, "workspace", "project", "delete", "old"); err != nil || out != "Deleted project \"Old\".\n" || !strings.Contains(errOut, `This deletes project "Old" for good.`) {
		t.Errorf("delete: %v %q %q", err, out, errOut)
	}
	for want, args := range map[string][]string{
		"nothing to change: use --name or --description": {"edit", "Billing"},
		`no project named "Nope" (capiflow workspace pr`: {"show", "Nope"},
		"nothing was deleted":                            {"delete", "Old"},
	} {
		if _, _, err := run(t, append([]string{"workspace", "project"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", args, err)
		}
	}
	srv.answers["DELETE ws/projects/p2"] = []string{refusing(409, "Old still has 1 workflow")}
	if _, _, err := run(t, "workspace", "project", "delete", "Old", "--yes"); err == nil || err.Error() != "Old still has 1 workflow" {
		t.Errorf("one that is not empty: %v", err)
	}
	srv.answers["GET ws/projects"] = []string{"[]"}
	if _, _, err := run(t, "workspace", "project", "show", "Nope"); err == nil || err.Error() != `the workspace has no project: capiflow workspace project create NAME` {
		t.Errorf("no projects: %v", err)
	}
}

// Folders are found by path or name in the project named, or in the first.
func TestFolderCommands(t *testing.T) {
	srv := play(t, map[string]string{"GET ws/projects": "[" + billing + `,{"id":"p2","name":"Old"}]`, "GET ws/projects/p1": inBilling, "GET ws/projects/p2": `{"project":{"id":"p2","name":"Old"}}`,
		"GET ws/tables":               `[{"name":"invoices","folderId":"f1"},{"name":"clients"}]`,
		"POST ws/projects/p1/folders": `{"id":"f9","name":"Weekly"}`, "PATCH ws/projects/p1/folders/f2": `{"id":"f2","name":"Every day"}`, "DELETE ws/projects/p1/folders/f3": `{}`})
	if out, _, err := run(t, "workspace", "folder"); err != nil || flat(out) != "FOLDER WORKFLOWS TABLES ID Old 0 0 f3 Reports 0 1 f1 Reports/Daily 1 0 f2" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "workspace", "folder", "list", "--project", "Old"); err != nil || out != "The project Old has no folder. Create one with: capiflow workspace folder create NAME --project Old\n" {
		t.Errorf("a project without any: %v %q", err, out)
	}
	if out, _, err := run(t, "workspace", "folder", "-o", "json"); err != nil || !strings.Contains(out, `"parentId": "f1"`) {
		t.Errorf("list for programs: %v\n%s", err, out)
	}
	const at = "PATCH ws/projects/p1/folders/f2"
	for _, c := range []struct {
		args []string
		what string
		sent map[string]any
		out  string
	}{
		{[]string{"create", "Weekly", "--parent", "Reports"}, "POST ws/projects/p1/folders", map[string]any{"name": "Weekly", "parentId": "f1"}, "Created folder \"Weekly\" in the project Billing.\n"},
		{[]string{"create", "Weekly", "--project", "billing"}, "POST ws/projects/p1/folders", map[string]any{"name": "Weekly"}, "Created folder \"Weekly\" in the project Billing.\n"},
		{[]string{"edit", "Reports/Daily", "--name", "Every day"}, at, map[string]any{"name": "Every day"}, "Updated folder \"Every day\".\n"},
		{[]string{"move", "daily", "--root"}, at, map[string]any{"parentId": ""}, "Moved folder \"Every day\".\n"},
		{[]string{"move", "Daily", "--parent", "Old"}, at, map[string]any{"parentId": "f3"}, "Moved folder \"Every day\".\n"},
	} {
		out, _, err := run(t, append([]string{"workspace", "folder"}, c.args...)...)
		if err != nil || out != c.out || !reflect.DeepEqual(srv.sent(t, c.what), c.sent) {
			t.Errorf("%v: %q %v, sent %v", c.args, out, err, srv.sent(t, c.what))
		}
	}
	srv.took()
	if out, _, err := run(t, "workspace", "folder", "delete", "Old"); err != nil || out != "Deleted folder \"Old\".\n" || !slices.Contains(srv.took(), "DELETE ws/projects/p1/folders/f3") {
		t.Errorf("delete: %v %q", err, out)
	}
	for want, args := range map[string][]string{
		"nothing to change: use --name":                                       {"edit", "Old"},
		"say where: --parent FOLDER, or --root":                               {"move", "Old"},
		`no folder "Nope" in the project Billing`:                             {"move", "Old", "--parent", "Nope"},
		`no folder "Attic" in the project Billing`:                            {"delete", "Attic"},
		`no folder "Cellar" in the project Bill`:                              {"edit", "Cellar", "--name", "x"},
		`no folder "Loft" in the project Billing`:                             {"create", "x", "--parent", "Loft"},
		`no project named "Sales" (capiflow workspace project lists them)`:    {"create", "x", "--project", "Sales"},
		`no project named "Shipping" (capiflow workspace project lists them)`: {"delete", "x", "--project", "Shipping"},
		`no project named "Stock" (capiflow workspace project lists them)`:    {"edit", "x", "--name", "y", "--project", "Stock"},
		`no project named "Garden" (capiflow workspace project lists them)`:   {"list", "--project", "Garden"},
	} {
		if _, _, err := run(t, append([]string{"workspace", "folder"}, args...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %s", args, err, want)
		}
	}
	srv.answers["DELETE ws/projects/p1/folders/f3"] = []string{refusing(409, "the folder is not empty")}
	if _, _, err := run(t, "workspace", "folder", "delete", "Old"); err == nil || err.Error() != "the folder is not empty" {
		t.Errorf("one that is not empty: %v", err)
	}
}

func TestAudit(t *testing.T) {
	srv := play(t, map[string]string{"GET ws/projects": "[" + billing + "]", "GET ws/audit": `[{"createdAt":"2026-12-01T12:00:00Z","userName":"Ana","via":"cli","action":"workflow.publish","target":"w1","targetName":"Daily report"},{"createdAt":"2026-12-01T12:00:00Z","actor":"system","action":"execution.start","target":"e1"}]` + "\nWHEN,WHO\n",
		"GET /audit": `[{"createdAt":"2026-12-01T12:00:00Z","userName":"Ana","action":"auth.login","ip":"192.0.2.10"}]`})
	out, _, err := run(t, "workspace", "audit", "--project", "Billing", "--action", "workflow.", "--actor", "user", "--limit", "5")
	if err != nil || !strings.Contains(flat(out), "WHEN WHO VIA ACTION TARGET") || !strings.Contains(flat(out), "Ana cli workflow.publish Daily report") || !strings.Contains(flat(out), "system - execution.start e1") {
		t.Errorf("%v\n%s", err, out)
	}
	if got := srv.took(); !slices.Equal(got, []string{"GET ws/projects", "GET ws/audit?action=workflow.&actor=user&limit=5&projectId=p1"}) {
		t.Errorf("asked %v", got)
	}
	if out, _, err := run(t, "workspace", "audit", "-o", "csv"); err != nil || out != "WHEN,WHO" {
		t.Errorf("csv: %v %q", err, out)
	}
	if out, _, err := run(t, "admin", "audit"); err != nil || !strings.HasSuffix(flat(out), "Ana - auth.login - 192.0.2.10") {
		t.Errorf("the server's: %v\n%s", err, out)
	}
	if got := srv.took(); !slices.Equal(got, []string{"GET ws/audit?format=csv", "GET /audit?limit=50"}) {
		t.Errorf("asked %v", got)
	}
	if _, _, err := run(t, "workspace", "audit", "--project", "Nope"); err == nil || !strings.Contains(err.Error(), `no project named "Nope"`) {
		t.Errorf("another project: %v", err)
	}
}
