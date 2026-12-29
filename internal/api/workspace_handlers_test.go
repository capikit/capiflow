package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/autodeploy"
	"github.com/capikit/capiflow/internal/domain"
)

// A workspace is renamed and passed on by its owner, and left by anyone else.
func TestWorkspaceRenamePassOnLeave(t *testing.T) {
	f := ctlServer(t)
	ctx := context.Background()
	ana, asAna := memberOf(t, f, "ana@example.com", domain.RoleAdmin)
	_, asBruno := memberOf(t, f, "bruno@example.com", domain.RoleViewer)
	asOwner := f.key(t, f.admin.ID, "owner")
	base := f.server + "/api/v1/workspaces/" + f.ws
	call := func(key, method, path, body string) (int, string) {
		t.Helper()
		return send(t, method, base+path, body, map[string]string{"Authorization": "Bearer " + key})
	}

	for _, c := range []struct {
		key, method, path, body string
		code                    int
		says                    string
	}{
		{asAna, "PATCH", "/", `{"name":"Theirs"}`, http.StatusForbidden, "only the owner"},
		{asOwner, "PATCH", "/", `{"name":"  "}`, http.StatusBadRequest, "required"},
		{asOwner, "PATCH", "/", `{"name":"` + strings.Repeat("x", 201) + `"}`, http.StatusBadRequest, "too long"},
		{asOwner, "PATCH", "/", `{"name":" Harbor Coffee "}`, http.StatusOK, `"name":"Harbor Coffee"`},
		{asAna, "POST", "/owner", `{"userId":"` + ana.ID + `"}`, http.StatusForbidden, "only the owner"},
		{asOwner, "POST", "/owner", `{"userId":"nobody"}`, http.StatusNotFound, ""},
		{asOwner, "POST", "/leave", ``, http.StatusBadRequest, "you own this workspace"},
		{asOwner, "POST", "/owner", `{"userId":"` + ana.ID + `"}`, http.StatusOK, `"role":"admin"`},
		{asOwner, "PATCH", "/", `{"name":"Mine again"}`, http.StatusForbidden, "only the owner"},
		{asOwner, "POST", "/leave", ``, http.StatusNoContent, ""},
		{asOwner, "GET", "/", ``, http.StatusNotFound, ""},
		{asBruno, "POST", "/leave", ``, http.StatusNoContent, ""},
	} {
		if code, body := call(c.key, c.method, c.path, c.body); code != c.code || !strings.Contains(body, c.says) {
			t.Errorf("%s %s %s: %d %s, want %d %q", c.method, c.path, c.body, code, body, c.code, c.says)
		}
	}
	if got, _ := f.st.MemberRole(ctx, f.ws, ana.ID); got != domain.RoleOwner {
		t.Errorf("the new owner is %q", got)
	}
	code, body := call(asAna, "GET", "/", "")
	var ws struct {
		Name     string
		Role     domain.Role
		Contents domain.WorkspaceContents
	}
	if err := json.Unmarshal([]byte(body), &ws); err != nil || code != http.StatusOK || ws.Name != "Harbor Coffee" || ws.Role != domain.RoleOwner || ws.Contents.Members != 1 || ws.Contents.Projects != 1 {
		t.Errorf("the workspace after all of it: %d %s %v", code, body, err)
	}
	log, _ := f.st.ListAudit(ctx, domain.AuditQuery{WorkspaceID: f.ws})
	var did []string
	for _, e := range log {
		did = append(did, e.Action)
	}
	if got := strings.Join(did, " "); got != "member.leave member.leave workspace.owner workspace.rename" {
		t.Errorf("recorded: %s", got)
	}
}

// Deleting a workspace asks for its name, says what comes first while
// something is at work in it, and then takes everything: what is in the
// database, the tables and the pictures.
func TestDeleteWorkspace(t *testing.T) {
	f := restServer(t).ctlFixture
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.api.Engine.Start(ctx)
	x := f.tenant(t, "closing", &domain.User{Email: "ana@example.com", Name: "Ana"})
	stays := f.tenant(t, "staying", &domain.User{Email: "bia@example.com", Name: "Bia"})
	files := map[string]string{"pictures": filepath.Join(f.api.Media.Dir, x.ws)}
	files["tables"], _ = f.api.UserData.Path(x.ws)
	for what, p := range files {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s before: %v", what, err)
		}
	}
	del := func(name string) (int, string) {
		t.Helper()
		code, b := x.call(t, f.server, "DELETE", "?name="+url.QueryEscape(name), nil)
		return code, string(b)
	}

	if code, body := del("something else"); code != http.StatusBadRequest || !strings.Contains(body, "exact name") {
		t.Errorf("another name: %d %s", code, body)
	}
	// A run that waits for an answer has not ended.
	g := domain.Graph{Nodes: []domain.Node{{ID: "t", Type: "trigger.manual", Name: "Start"},
		{ID: "w", Type: "core.approval", Name: "Ask", Params: map[string]any{"message": "Go on?"}}},
		Edges: []domain.Edge{{ID: "e", Source: "t", SourcePort: "main", Target: "w", TargetPort: "main"}}}
	ex := &domain.Execution{WorkspaceID: x.ws, WorkflowID: x.ids["/workflows/{id}"], Mode: domain.ModeManual, Graph: g}
	if err := f.api.Engine.Submit(ctx, ex); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); len(f.api.Engine.Waits(x.ws, "")) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the run did not pause")
		}
	}
	if code, body := del("closing"); code != http.StatusConflict || !strings.Contains(body, "1 execution") {
		t.Errorf("with a run waiting: %d %s", code, body)
	}
	f.api.Engine.Cancel(ex.ID)
	if _, err := f.api.Engine.Wait(ctx, x.ws, ex.ID); err != nil {
		t.Fatal(err)
	}

	// Files the server applies to it would bring things back.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "closing"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "closing", "orders.yaml"), []byte("table: orders\ncolumns: {item: text}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.api.Manifests = &autodeploy.Watcher{Dir: dir, Log: f.api.Log, Workspaces: f.st.AllWorkspaces,
		Apply: func(context.Context, domain.Workspace, []byte) (string, error) { return "applied", nil }}
	f.api.Manifests.Scan(ctx)
	if code, body := del("closing"); code != http.StatusConflict || !strings.Contains(body, "manifests folder") {
		t.Errorf("with files in the manifests folder: %d %s", code, body)
	}
	if err := os.RemoveAll(filepath.Join(dir, "closing")); err != nil {
		t.Fatal(err)
	}
	f.api.Manifests.Scan(ctx)

	if code, body := del("closing"); code != http.StatusNoContent {
		t.Fatalf("deleting: %d %s", code, body)
	}
	if code, _ := x.call(t, f.server, "GET", "", nil); code != http.StatusNotFound {
		t.Errorf("it still answers: %d", code)
	}
	for what, p := range files {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("its %s are still there: %v", what, err)
		}
	}
	if code, b := stays.call(t, f.server, "GET", "/tables/staying_orders/rows", nil); code != http.StatusOK || !strings.Contains(string(b), "staying") {
		t.Errorf("another workspace lost its rows: %d %s", code, b)
	}
	log, _ := f.st.ListAudit(ctx, domain.AuditQuery{ActionPrefix: "workspace."})
	if len(log) != 1 || log[0].Action != "workspace.delete" || log[0].TargetName != "closing" || log[0].WorkspaceID != "" {
		t.Errorf("recorded for the server: %+v", log)
	}
}

// What capiflow does to a whole workspace, and what its saved login keeps of it.
func TestWorkspaceCommands(t *testing.T) {
	f := ctlServer(t)
	ctx := context.Background()
	ana, _ := memberOf(t, f, "ana@example.com", domain.RoleAdmin)
	saved := filepath.Join(t.TempDir(), "ctl.yaml")
	t.Setenv("CAPIFLOW_CTL_CONFIG", saved)
	for _, k := range []string{"CAPIFLOW_SERVER", "CAPIFLOW_WORKSPACE", "CAPIFLOW_TOKEN"} {
		t.Setenv(k, "")
	}
	ctlOK(t, "login", f.server, "--name", "office", "--token", f.key(t, f.admin.ID, "k"))
	inUse := func(want string) {
		t.Helper()
		b, _ := os.ReadFile(saved)
		if got := strings.Contains(string(b), want); !got {
			t.Fatalf("the saved login has no %q:\n%s", want, b)
		}
	}

	has(t, ctlOK(t, "workspace", "create", "Harbor Coffee"), `Created workspace "Harbor Coffee"`, `capiflow use "Harbor Coffee"`)
	ctlOK(t, "use", "Harbor Coffee")
	ctlOK(t, "table", "create", "orders", "--column", "item:text")
	ctlOK(t, "table", "row", "create", "orders", "--set", "item=beans")
	has(t, ctlOK(t, "workspace", "show"), "Harbor Coffee", "Your role: owner", "Members:   1", "Holds:     1 table (1 row)")
	has(t, ctlOK(t, "workspace", "show", "Main", "-o", "json"), `"name": "Main"`, `"projects": 1`)

	ctlFails(t, "nothing to change", "workspace", "edit", "Harbor Coffee")
	has(t, ctlOK(t, "workspace", "edit", "Harbor Coffee", "--name", "Harbor"), "The workspace Harbor Coffee is now called Harbor.")
	inUse("Harbor")

	ctlFails(t, "you own this workspace", "workspace", "leave", "Harbor", "--yes")
	ctlFails(t, `no workspace named "Nowhere"`, "workspace", "delete", "Nowhere", "--yes")
	ctlFails(t, "add --yes", "workspace", "delete", "Harbor")
	ctlFails(t, "add --yes", "workspace", "leave", "Main")
	has(t, ctlOK(t, "workspace", "delete", "Harbor", "--yes"), "Deleted the workspace Harbor.", "Choose another with: capiflow use Main")
	// With none chosen and only one left, commands go there.
	ctlOK(t, "table")
	has(t, ctlOK(t, "workspace", "show"), "Main")

	// The owner passes the workspace on, and then may leave it.
	ctlOK(t, "use", "Main")
	ctlFails(t, "add --yes", "workspace", "member", "edit", "ana@example.com", "--role", "owner")
	has(t, ctlOK(t, "workspace", "member", "edit", "ana@example.com", "--role", "owner", "--yes"), "ana@example.com now owns the workspace Main; you are an admin of it.")
	if role, _ := f.st.MemberRole(ctx, f.ws, ana.ID); role != domain.RoleOwner {
		t.Fatalf("ana is %q", role)
	}
	has(t, ctlOK(t, "workspace", "leave", "Main", "--yes"), "You left the workspace Main.", "You are in no workspace now. Create one with: capiflow workspace create NAME")
	has(t, ctlOK(t, "workspace", "create", "New start"), `Created workspace "New start"`)
}
