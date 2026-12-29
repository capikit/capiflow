package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/serverbox"
)

// boxSays is what the API tells about the capibox of the server.
type boxSays struct {
	serverbox.Status
	Code  string
	Error struct{ Code, Field, Message string }
}

func (s *restSetup) box(t *testing.T, who, method, path string, body any) (int, boxSays, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	code, raw := send(t, method, s.server+"/api/v1/capibox"+path, string(b), map[string]string{"Authorization": "Bearer " + who})
	var out boxSays
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, raw)
		}
	}
	if strings.Contains(raw, capiboxtest.Key) {
		t.Errorf("%s %s tells the key: %s", method, path, raw)
	}
	return code, out, raw
}

// did lists what the activity of a workspace ("": the server) has of a kind,
// the newest first.
func (f *ctlFixture) did(t *testing.T, ws, prefix string) (out []string) {
	t.Helper()
	list, err := f.st.ListAudit(t.Context(), domain.AuditQuery{WorkspaceID: ws, ActionPrefix: prefix})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range list {
		out = append(out, e.Action+" "+e.TargetName)
	}
	return out
}

// An administrator links the server to a capibox that answers, tries a link
// first, changes a part of it and ends it. Its key is never told again.
func TestLinkTheServerToACapibox(t *testing.T) {
	s := restServer(t)
	srv := capiboxtest.New(t)
	srv.Answer("GET /infra/container/capiflow", map[string]any{"kind": "container", "name": "capiflow"})
	good := map[string]any{"url": srv.URL, "apiKey": capiboxtest.Key}

	for _, c := range [][2]string{{"GET", ""}, {"PUT", ""}, {"DELETE", ""}, {"POST", "/test"}} {
		if code, out, _ := s.box(t, s.editor, c[0], c[1], good); code != http.StatusForbidden || out.Error.Code != "forbidden" {
			t.Errorf("%s %s by somebody who is no administrator: %d %+v", c[0], c[1], code, out)
		}
	}
	if code, out, _ := s.box(t, s.admin, "GET", "", nil); code != http.StatusOK || out.State != "off" || out.From != "" || out.Code != "" || out.HasKey {
		t.Errorf("none: %d %+v", code, out)
	}
	s.api.Docker = func(context.Context) bool { return true }
	if _, out, _ := s.box(t, s.admin, "GET", "", nil); out.Code != "docker" {
		t.Errorf("code with Docker alone: %+v", out)
	}
	s.api.Docker = func(context.Context) bool { return false }
	if _, out, _ := s.box(t, s.admin, "GET", "", nil); out.Code != "" {
		t.Errorf("code with a Docker that does not answer: %+v", out)
	}

	for field, bad := range map[string]map[string]any{
		"url":       {"apiKey": capiboxtest.Key},
		"apiKey":    {"url": srv.URL},
		"workspace": {"url": srv.URL, "apiKey": capiboxtest.Key, "workspace": "Elsewhere"},
		"container": {"url": srv.URL, "apiKey": capiboxtest.Key, "container": "ghost"},
	} {
		for _, way := range [][2]string{{"PUT", ""}, {"POST", "/test"}} {
			if code, out, raw := s.box(t, s.admin, way[0], way[1], bad); code != http.StatusBadRequest || out.Error.Field != field {
				t.Errorf("%s %v: %d %s", way[0], bad, code, raw)
			}
		}
	}
	if code, out, raw := s.box(t, s.admin, "PUT", "", map[string]any{"url": srv.URL, "apiKey": "cbx_other"}); code != http.StatusBadRequest || out.Error.Field != "apiKey" {
		t.Errorf("a wrong key: %d %s", code, raw)
	}

	// Trying a link keeps nothing.
	if code, out, raw := s.box(t, s.admin, "POST", "/test", good); code != http.StatusOK || out.Version != "0.1.0" || out.Workspace != "Shop" {
		t.Errorf("trying it: %d %s", code, raw)
	}
	if _, out, _ := s.box(t, s.admin, "GET", "", nil); out.From != "" || out.URL != "" {
		t.Errorf("after trying: %+v", out)
	}

	if code, out, raw := s.box(t, s.admin, "PUT", "", good); code != http.StatusOK || out.State != "ok" || out.From != "panel" || out.Code != "capibox" || !out.HasKey || out.Version != "0.1.0" || out.URL != srv.URL {
		t.Fatalf("linked: %d %s", code, raw)
	}
	if link, ok := s.api.Box.Link(); !ok || link.Key != capiboxtest.Key {
		t.Errorf("the link is %v", ok)
	}
	// What is left out stays, and trying it again needs nothing.
	if code, out, raw := s.box(t, s.admin, "PUT", "", map[string]any{"container": "capiflow"}); code != http.StatusOK || out.Container != "capiflow" || out.URL != srv.URL || !out.HasKey {
		t.Errorf("a part of it: %d %s", code, raw)
	}
	if code, _, raw := s.box(t, s.admin, "POST", "/test", nil); code != http.StatusOK {
		t.Errorf("trying what there is: %d %s", code, raw)
	}
	if code, out, raw := s.box(t, s.admin, "PUT", "", map[string]any{"url": "http://127.0.0.1:1"}); code != http.StatusBadRequest || out.Error.Field != "apiKey" {
		t.Errorf("the key went to another address: %d %s", code, raw)
	}

	// Nobody who is told what the administrator sees is told the key, and a
	// capibox that is gone says so.
	srv.Close()
	if code, out, raw := s.box(t, s.admin, "GET", "", nil); code != http.StatusOK || out.State != "error" || out.Message == "" || out.Code != "capibox" {
		t.Errorf("gone: %d %s", code, raw)
	}
	for range 2 {
		if code, _, raw := s.box(t, s.admin, "DELETE", "", nil); code != http.StatusNoContent {
			t.Errorf("ending it: %d %s", code, raw)
		}
	}
	if _, out, _ := s.box(t, s.admin, "GET", "", nil); out.State != "off" || out.HasKey {
		t.Errorf("ended: %+v", out)
	}
	want := []string{"instance.capibox.remove " + srv.URL, "instance.capibox.save " + srv.URL, "instance.capibox.save " + srv.URL}
	if got := s.did(t, "", "instance.capibox"); !slices.Equal(got, want) {
		t.Errorf("the activity has %v, want %v", got, want)
	}
}

// A link of the settings file is changed there, and not here.
func TestTheCapiboxOfTheSettings(t *testing.T) {
	s := restServer(t)
	srv := capiboxtest.New(t)
	s.api.Box.Fixed = serverbox.Settings{URL: srv.URL, Key: capiboxtest.Key}
	if code, out, raw := s.box(t, s.admin, "GET", "", nil); code != http.StatusOK || out.From != "config" || out.State != "ok" {
		t.Errorf("%d %s", code, raw)
	}
	for _, how := range []string{"PUT", "DELETE"} {
		if code, out, raw := s.box(t, s.admin, how, "", map[string]any{"container": "x"}); code != http.StatusConflict || !strings.Contains(out.Error.Message, "capibox.url") {
			t.Errorf("%s: %d %s", how, code, raw)
		}
	}
	if got := s.did(t, "", "instance.capibox"); len(got) != 0 {
		t.Errorf("the activity has %v", got)
	}
}

// Who sees a workspace sees what its capibox has: names and how each is,
// through a connection of that workspace and of no other.
func TestCapiboxOfTheWorkspace(t *testing.T) {
	s := restServer(t)
	list := func(token, ws, kind, connection string) (int, string) {
		t.Helper()
		code, raw, _ := doReq(t, "GET", s.server+"/api/v1/workspaces/"+ws+"/capibox/"+kind+"?connection="+connection, token, nil)
		return code, raw
	}
	if code, raw := list(s.viewer, s.ws, "container", ""); code != http.StatusBadRequest || !strings.Contains(raw, "no connection to a capibox") {
		t.Errorf("without a connection: %d %s", code, raw)
	}
	box := s.boxOf(t)
	box.Answer("GET /infra/container", []map[string]any{{"kind": "container", "name": "shop", "env": map[string]any{"TOKEN": "made-up"}, "status": map[string]any{"state": "ready", "summary": "2/2 ready"}}, {"kind": "container", "name": "new"}})
	for _, name := range []string{"", "Harbor"} {
		if code, raw := list(s.viewer, s.ws, "container", name); code != http.StatusOK || strings.TrimSpace(raw) != `[{"name":"shop","state":"ready","summary":"2/2 ready"},{"name":"new"}]` {
			t.Errorf("connection %q: %d %s", name, code, raw)
		}
	}
	asked := len(box.Asked())
	for kind, want := range map[string]string{"secret": `"field":"kind"`, "config": `"field":"kind"`, "everything": `"field":"kind"`} {
		if code, raw := list(s.admin, s.ws, kind, ""); code != http.StatusBadRequest || !strings.Contains(raw, want) {
			t.Errorf("%s: %d %s", kind, code, raw)
		}
	}
	// Somebody of another workspace: not this one, and not its connection.
	other := &domain.User{Email: "bia@example.com", Name: "Bia"}
	if err := s.st.CreateUser(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	ws, err := s.st.CreateWorkspace(t.Context(), "Elsewhere", other.ID)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := s.st.ListCredentials(t.Context(), s.ws)
	if err != nil || len(theirs) != 1 {
		t.Fatal(theirs, err)
	}
	bia := s.key(t, other.ID, "bia")
	if code, raw := list(bia, s.ws, "container", ""); code != http.StatusNotFound {
		t.Errorf("another workspace: %d %s", code, raw)
	}
	for _, name := range []string{"Harbor", theirs[0].ID} {
		if code, raw := list(bia, ws.ID, "container", name); code != http.StatusBadRequest || !strings.Contains(raw, "no connection to a capibox") {
			t.Errorf("a connection of another workspace: %d %s", code, raw)
		}
	}
	if len(box.Asked()) != asked {
		t.Errorf("the capibox was asked: %v", box.Names()[asked:])
	}
	box.Answer("GET /infra/job", capiboxtest.Refusal{Status: 503, Code: "unavailable", Message: "restarting"})
	if code, raw := list(s.viewer, s.ws, "job", ""); code != http.StatusBadGateway || !strings.Contains(raw, `"code":"capibox"`) || !strings.Contains(raw, "restarting") {
		t.Errorf("a capibox that refuses: %d %s", code, raw)
	}
}

// addressSays is what the API tells about the address of an app.
type addressSays struct {
	Domain, URL, State, Message, HTTPS string
	Error                              struct{ Code, Field, Message string }
}

func (s *restSetup) address(t *testing.T, who, method string, a domain.App, body string) (int, addressSays, string) {
	t.Helper()
	code, raw := s.restDo(t, method, "/apps/"+a.ID+"/address", who, body)
	var out addressSays
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: %v in %s", method, err, raw)
	}
	return code, out, raw
}

func (s *restSetup) newApp(t *testing.T, name string) domain.App {
	t.Helper()
	code, raw := s.restDo(t, "POST", "/apps", s.editor, `{"name":"`+name+`"}`)
	var a domain.App
	if err := json.Unmarshal([]byte(raw), &a); err != nil || code != http.StatusCreated {
		t.Fatalf("%d %s %v", code, raw, err)
	}
	return a
}

// An editor gives an app an address of its own and takes it away; nobody
// else, and no address that is not free.
func TestTheAddressOfAnApp(t *testing.T) {
	s := restServer(t)
	a, b := s.newApp(t, "Shop"), s.newApp(t, "Orders")
	if code, out, raw := s.address(t, s.viewer, "GET", a, ""); code != http.StatusOK || out.State != "off" || out.URL != "" {
		t.Errorf("without one: %d %s", code, raw)
	}
	if code, _, raw := s.address(t, s.viewer, "PUT", a, `{"domain":"shop.example.com"}`); code != http.StatusForbidden {
		t.Errorf("by a viewer: %d %s", code, raw)
	}
	code, out, raw := s.address(t, s.editor, "PUT", a, `{"domain":" Shop.Example.com. "}`)
	if code != http.StatusOK || out.Domain != "shop.example.com" || out.State != "ok" || !strings.HasPrefix(out.URL, "http://shop.example.com:") {
		t.Fatalf("given: %d %s", code, raw)
	}
	at := out.URL
	for body, field := range map[string]string{`{}`: "domain", `{"domain":"shop"}`: "domain", `{"domain":"127.0.0.1"}`: "domain", `{"domain":"*.example.com"}`: "domain", `{"domain":"shop.example.com"}`: ""} {
		code, out, raw := s.address(t, s.editor, "PUT", b, body)
		if code != http.StatusBadRequest && code != http.StatusConflict || out.Error.Field != field && field != "" {
			t.Errorf("%s: %d %s", body, code, raw)
		}
	}

	// The app says it, alone and in the list.
	var one struct{ Domain, URL string }
	var all []struct{ ID, Domain, URL string }
	for path, into := range map[string]any{"/apps/" + a.ID: &one, "/apps": &all} {
		if code, raw := s.restDo(t, "GET", path, s.viewer, ""); code != http.StatusOK || json.Unmarshal([]byte(raw), into) != nil {
			t.Fatalf("%s: %d %s", path, code, raw)
		}
	}
	if one.URL != at || one.Domain != "shop.example.com" {
		t.Errorf("the app: %+v, want %s", one, at)
	}
	for _, x := range all {
		if want := map[string]string{a.ID: at}[x.ID]; x.URL != want {
			t.Errorf("in the list: %+v", x)
		}
	}

	if code, out, raw := s.address(t, s.editor, "PUT", a, `{"domain":""}`); code != http.StatusOK || out.State != "off" || out.Domain != "" {
		t.Errorf("taken away: %d %s", code, raw)
	}
	if code, _, raw := s.address(t, s.editor, "PUT", b, `{"domain":"shop.example.com"}`); code != http.StatusOK {
		t.Errorf("free again: %d %s", code, raw)
	}
	if got := s.did(t, s.ws, "app.address"); !slices.Equal(got, []string{"app.address Orders", "app.address Shop", "app.address Shop"}) {
		t.Errorf("the activity has %v", got)
	}
	ghost := domain.App{ID: domain.NewID()}
	for _, how := range []string{"GET", "PUT"} {
		if code, _, raw := s.address(t, s.editor, how, ghost, `{"domain":"x.example.com"}`); code != http.StatusNotFound {
			t.Errorf("%s of an app that is not there: %d %s", how, code, raw)
		}
	}
}

// Inside a capibox, the addresses are domains of it that lead to capiflow's
// own container, and the capibox does their HTTPS.
func TestTheAddressOfAnAppInACapibox(t *testing.T) {
	s := restServer(t)
	srv := capiboxtest.New(t)
	srv.Answer("GET /infra/container/capiflow", map[string]any{"kind": "container", "name": "capiflow"})
	if code, _, raw := s.box(t, s.admin, "PUT", "", map[string]any{"url": srv.URL, "apiKey": capiboxtest.Key, "container": "capiflow"}); code != http.StatusOK {
		t.Fatalf("%d %s", code, raw)
	}
	const path = "/infra/domain/shop.example.com"
	domains := map[string]any{"kind": "domain", "name": "shop.example.com", "to": "capiflow", "status": map[string]any{"state": "ready", "details": map[string]any{"url": "https://shop.example.com", "tls": map[string]any{"state": "issued"}}}}
	srv.Answer("POST /infra/apply", func(w http.ResponseWriter, r *http.Request) {
		srv.Answer("GET "+path, domains)
		w.Write([]byte(`{"results":[{"kind":"domain","name":"shop.example.com","action":"created"}]}`))
	})
	srv.Answer("DELETE "+path, map[string]any{})
	a := s.newApp(t, "Shop")
	if code, out, raw := s.address(t, s.editor, "PUT", a, `{"domain":"shop.example.com"}`); code != http.StatusOK || out.State != "ok" || out.URL != "https://shop.example.com" || out.HTTPS != "capibox" {
		t.Fatalf("%d %s", code, raw)
	}
	made := srv.Asked()[slices.Index(srv.Names(), "POST /infra/apply")].Body
	if !strings.Contains(made, `kind: domain\nname: shop.example.com\nto: capiflow`) {
		t.Errorf("the capibox was asked for %s", made)
	}
	var one struct{ URL string }
	if _, raw := s.restDo(t, "GET", "/apps/"+a.ID, s.viewer, ""); json.Unmarshal([]byte(raw), &one) != nil || one.URL != "https://shop.example.com" {
		t.Errorf("the app is at %s", raw)
	}

	// A name that leads to something else there keeps its owner.
	srv.Answer("GET /infra/domain/site.example.com", map[string]any{"kind": "domain", "name": "site.example.com", "to": "site"})
	if code, out, raw := s.address(t, s.editor, "PUT", a, `{"domain":"site.example.com"}`); code != http.StatusBadRequest || !strings.Contains(out.Error.Message, "already leads to site") {
		t.Errorf("a name that is taken there: %d %s", code, raw)
	}
	if code, out, _ := s.address(t, s.editor, "GET", a, ""); code != http.StatusOK || out.Domain != "shop.example.com" {
		t.Errorf("the address it had is gone: %+v", out)
	}

	// The domain goes away with the app.
	if code, raw := s.restDo(t, "DELETE", "/apps/"+a.ID, s.editor, ""); code != http.StatusNoContent {
		t.Fatalf("%d %s", code, raw)
	}
	if !slices.Contains(srv.Names(), "DELETE "+path) {
		t.Errorf("the domain is still in the capibox: %v", srv.Names())
	}
}
