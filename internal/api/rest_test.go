package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/auth"
	"github.com/capikit/capiflow/internal/domain"
)

// restSetup is ctlServer with an editor and a viewer of the workspace.
type restSetup struct {
	*ctlFixture
	admin, editor, viewer string // API keys
	editorUser            domain.User
}

func restServer(t *testing.T) *restSetup {
	t.Helper()
	f := ctlServer(t)
	ctx := context.Background()
	s := &restSetup{ctlFixture: f, admin: os.Getenv("CAPIFLOW_TOKEN")}
	for _, m := range []struct {
		email string
		role  domain.Role
		key   *string
	}{{"ed@example.com", domain.RoleEditor, &s.editor}, {"vi@example.com", domain.RoleViewer, &s.viewer}} {
		u := &domain.User{Email: m.email, Name: m.email}
		if err := f.st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		if err := f.st.UpsertMember(ctx, f.ws, u.ID, m.role); err != nil {
			t.Fatal(err)
		}
		*m.key = f.key(t, u.ID, m.email)
		if m.role == domain.RoleEditor {
			s.editorUser = *u
		}
	}
	return s
}

// restURL is the address of a path of the workspace.
func (s *restSetup) restURL(path string) string {
	return s.server + "/api/v1/workspaces/" + s.ws + path
}

// restDo sends a request with a JSON (or empty) body.
func (s *restSetup) restDo(t *testing.T, method, path, token, body string) (int, string) {
	t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	code, out, _ := doReq(t, method, s.restURL(path), token, rd)
	return code, out
}

// restWant checks the status and that the body holds every want.
func restWant(t *testing.T, code int, body string, wantCode int, wants ...string) {
	t.Helper()
	if code != wantCode {
		t.Fatalf("status %d, want %d: %s", code, wantCode, body)
	}
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Fatalf("missing %q in: %s", w, body)
		}
	}
}

func (s *restSetup) restAudit(t *testing.T, prefix string) []domain.AuditEvent {
	t.Helper()
	list, err := s.st.ListAudit(context.Background(), domain.AuditQuery{WorkspaceID: s.ws, ActionPrefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func doReq(t *testing.T, method, u, token string, body io.Reader) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequest(method, u, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b), res.Header
}

// restMCP calls an MCP tool with a key of the mcp scope of a user.
func (s *restSetup) restMCP(t *testing.T, userID string) func(tool string, args map[string]any) (string, error) {
	t.Helper()
	token, hash, err := auth.NewToken("cfl_")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.st.CreateAPIKey(context.Background(), userID, "agent", token[:10], hash, []string{"mcp"}, false); err != nil {
		t.Fatal(err)
	}
	return func(tool string, args map[string]any) (string, error) {
		r := httptest.NewRequest("POST", "/api/v1/mcp", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		return s.api.mcpTool(r, tool, args)
	}
}

func restHas(t *testing.T, out string, err error, wants ...string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v (%s)", err, out)
	}
	has(t, out, wants...)
}

func restFails(t *testing.T, out string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want an error with %q, got %v (%s)", want, err, out)
	}
}
