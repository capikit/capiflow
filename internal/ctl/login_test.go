package ctl

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const meInTwo = `{"user":{"name":"Ana","email":"ana@example.com"},"workspaces":[{"id":"` + testWorkspace + `","name":"Shop","role":"owner"},{"id":"ws2","name":"Back office","role":"editor"}]}`

// signInServer plays a server nobody is signed in to yet, and returns its
// address.
func signInServer(t *testing.T, answers map[string]string) (*played, string) {
	t.Helper()
	srv := play(t, answers)
	address := os.Getenv("CAPIFLOW_SERVER")
	for _, k := range []string{"CAPIFLOW_SERVER", "CAPIFLOW_TOKEN", "CAPIFLOW_WORKSPACE"} {
		t.Setenv(k, "")
	}
	return srv, address
}

// noBrowser keeps the tests from opening one.
func noBrowser(t *testing.T, opens bool) *string {
	t.Helper()
	old, link := openBrowser, new(string)
	openBrowser = func(l string) bool { *link = l; return opens }
	t.Cleanup(func() { openBrowser = old })
	return link
}

// A person at a terminal signs in through the browser: the code is shown
// here, and the key arrives when it is confirmed there.
func TestLoginThroughTheBrowser(t *testing.T) {
	quickly(t)
	const start = `{"code":"BCDF-2345","secret":"s1","path":"/cli-login?code=BCDF-2345","expiresIn":600}`
	srv, address := signInServer(t, map[string]string{"POST /cli-auth": start, "GET /auth/me": meInTwo,
		"POST /cli-auth/poll": refusing(503, "restarting") + "\n" + `{"status":"pending"}` + "\n" + `{"status":"approved","token":"lf_new","workspace":"ws2","user":"Ana"}`})
	link := noBrowser(t, true)
	atTerminal(t)
	out, errOut, err := run(t, "login", address, "--name", "prod")
	if err != nil {
		t.Fatalf("%v\n%s", err, errOut)
	}
	if !strings.Contains(out, "Logged in to "+address+` as Ana, workspace "Back office" (editor).`+"\n"+`Saved as the context "prod"`) || !strings.Contains(out, "This login covers all your workspaces (Shop, Back office)") {
		t.Errorf("wrote %q", out)
	}
	if !strings.Contains(errOut, "Confirm the code BCDF-2345 in the browser to sign in:\n\n  "+address+"/cli-login?code=BCDF-2345\n") || !strings.Contains(errOut, "The browser was opened.") || *link != address+"/cli-login?code=BCDF-2345" {
		t.Errorf("said %q, opened %s", errOut, *link)
	}
	if strings.Contains(out+errOut, "lf_new") {
		t.Error("the key is shown")
	}
	if got := srv.sent(t, "POST /cli-auth/poll"); got["code"] != "BCDF-2345" || got["secret"] != "s1" {
		t.Errorf("asked with %v", got)
	}
	if s, err := Load(); err != nil || s.Token != "lf_new" || s.Workspace != "ws2" || s.Context != "prod" {
		t.Errorf("saved %+v, %v", s, err)
	}

	for name, c := range map[string]struct{ start, poll, want string }{
		"refused there":  {start, `{"status":"denied"}`, "the sign-in was refused in the browser"},
		"gone":           {start, refusing(410, "the sign-in request expired; run capiflow login again"), "the sign-in request expired"},
		"nobody answers": {`{"code":"BCDF-2345","path":"/x","expiresIn":0}`, "", "nobody answered"},
		"not a capiflow": {"404 <html>", "", "the server did not start a sign-in (is it capiflow, at this address?)"},
	} {
		_, address := signInServer(t, map[string]string{"POST /cli-auth": c.start, "POST /cli-auth/poll": c.poll})
		noBrowser(t, false)
		atTerminal(t)
		if _, errOut, err := run(t, "login", address); err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(errOut, "was opened") {
			t.Errorf("%s: %v %q", name, err, errOut)
		}
		if s, err := Load(); err == nil {
			t.Errorf("%s: saved %+v", name, s)
		}
	}
}

// A script pipes an API key, or gives it; a person may type one.
func TestLoginWithAKey(t *testing.T) {
	for name, c := range map[string]struct {
		piped, typed string
		args         []string
		want         string // "" when it signs in
	}{
		"piped":      {piped: "lf_ok\nmore\n"},
		"no newline": {piped: "lf_ok"},
		"typed":      {typed: "lf_ok", args: []string{"--with-token"}},
		"given":      {args: []string{"--token", "lf_ok"}},
		"nothing":    {piped: "\n", want: "no API key given: pipe one in, or run this in a terminal to sign in through the browser"},
		"no answer":  {typed: " ", args: []string{"--with-token"}, want: "no API key given"},
	} {
		_, address := signInServer(t, map[string]string{"GET /auth/me": meInTwo})
		if c.typed != "" {
			atTerminal(t, c.typed)
		} else {
			noTerminal(t)
		}
		typeIn(t, c.piped)
		out, _, err := run(t, append([]string{"login", address, "--workspace", "back office"}, c.args...)...)
		if (err == nil) != (c.want == "") || err != nil && err.Error() != c.want {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
		workspaceFlag = "" // that of the command before
		s, _ := Load()
		if c.want == "" && (s.Token != "lf_ok" || s.WorkspaceName != "Back office" || s.Context != strings.TrimPrefix(address, "http://") || !strings.Contains(out, "Logged in to ")) {
			t.Errorf("%s: saved %+v\n%s", name, s, out)
		}
	}
	for want, args := range map[string][]string{
		"name the server: capiflow login https://capiflow.example.com": {"login"},
		"a context name has no spaces or slashes":                      {"login", "x.example.com", "--name", "my server"},
		"is the name of this machine's own server":                     {"login", "x.example.com", "--name", "local"},
		"server must be a URL such as https://capiflow.example.com":    {"login", "ftp://x.example.com", "--token", "x"},
	} {
		if _, _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v", args, err)
		}
	}
	_, address := signInServer(t, map[string]string{"GET /auth/me": `{"user":{"name":"Ana"}}`})
	if _, _, err := run(t, "login", address, "--token", "x"); err == nil || err.Error() != "this account belongs to no workspace" {
		t.Errorf("in no workspace: %v", err)
	}
	_, address = signInServer(t, map[string]string{"GET /auth/me": refusing(401, "x")})
	if _, _, err := run(t, "login", address, "--token", "x"); err == nil || !strings.Contains(err.Error(), "the server refused the token") {
		t.Errorf("a wrong key: %v", err)
	}
}

// A certificate nobody vouches for is refused, unless --insecure says it is
// known; and the key never follows a server to another address.
func TestLoginKeepsTheKeySafe(t *testing.T) {
	scratch(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, meInTwo) }))
	defer srv.Close()
	srv.Config.ErrorLog = nil
	if _, _, err := run(t, "login", srv.URL, "--token", "lf_ok"); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("a certificate of nobody: %v", err)
	}
	if _, errOut, err := run(t, "login", srv.URL, "--token", "lf_ok", "--insecure"); err != nil || !strings.Contains(errOut, "warning: --insecure: the server's certificate is not checked") {
		t.Errorf("--insecure: %v %q", err, errOut)
	}

	stolen := ""
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { stolen = r.Header.Get("Authorization") }))
	defer other.Close()
	covServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	})
	if _, _, err := run(t, "workspace"); err == nil || !strings.Contains(err.Error(), "the server redirected to another host") || stolen != "" {
		t.Errorf("sent on to another host: %v, which got %q", err, stolen)
	}
}

// What capiflow version asks: which server is in use, and what it runs.
func TestServerVersion(t *testing.T) {
	srv := play(t, map[string]string{"GET /auth/me": meInTwo})
	srv.version = "v0.3.0"
	signedIn(t)
	name, server, version, err := ServerVersion(t.Context())
	if err != nil || name != "prod" || !strings.HasPrefix(server, "http://127.0.0.1:") || version != "v0.3.0" {
		t.Errorf("%s %s %s %v", name, server, version, err)
	}
	srv.answers["GET /auth/me"] = []string{refusing(401, "x")}
	if name, server, version, err := ServerVersion(t.Context()); err == nil || name != "prod" || server == "" || version != "" {
		t.Errorf("a key that is refused: %s %s %s %v", name, server, version, err)
	}
	scratch(t)
	if _, _, _, err := ServerVersion(t.Context()); err == nil {
		t.Error("no server at all")
	}
	if _, _, err := run(t, "status", "--context", "prod"); err == nil || ContextNamed() != "prod" {
		t.Errorf("the context named is %q, %v", ContextNamed(), err)
	}
}

func TestAPICommand(t *testing.T) {
	const reference = `{"base":"/api/v1","intro":"x","endpoints":[{"group":"System","method":"GET","path":"/health","access":"public","summary":"whether the server is up: {status}"},
		{"group":"Tables","method":"GET","path":"/workspaces/{ws}/tables","access":"view","summary":"the tables and how many rows each has"},{"group":"Tables","method":"POST","path":"/workspaces/{ws}/tables/{table}/rows","access":"edit","summary":"adds a row (its values by column)"}],
		"outside":[{"method":"POST","path":"/mcp","access":"signedIn","summary":"for programs that work for a person"}]}`
	srv := play(t, map[string]string{"GET /reference": oneLineOf(reference)})
	out, _, err := run(t, "api")
	if err != nil || !strings.HasPrefix(out, "REST API\n\nAddress  http://127.0.0.1:") || !strings.Contains(flat(out), "SECTION ROUTES System 1 Tables 2 Outside /api/v1 1 ") {
		t.Errorf("the sections: %v\n%s", err, out)
	}
	if out, _, err := run(t, "api", "POST", "/workspaces/{ws}/tables/{table}/rows"); err != nil || flat(out) != "TABLES POST /workspaces/{ws}/tables/{table}/rows adds a row (its values by column) Who: editors, administrators and owners of the workspace" {
		t.Errorf("one route: %v\n%s", err, out)
	}
	if out, _, err := run(t, "api", "mcp"); err != nil || !strings.HasPrefix(out, "OUTSIDE /API/V1\n") {
		t.Errorf("one outside: %v\n%s", err, out)
	}
	if _, _, err := run(t, "api", "spaceships"); err == nil || err.Error() != `no route of the API is about "spaceships"; capiflow api lists the sections` {
		t.Errorf("nothing: %v", err)
	}
	out, _, err = run(t, "api", "tables", "-o", "json")
	var got apiReference
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got.Endpoints) != 2 || len(got.Outside) != 0 || got.Base != "/api/v1" {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	srv.took()
	srv.answers["GET /reference"] = []string{"# The API"}
	if out, _, err := run(t, "api", "table", "rows", "-o", "markdown"); err != nil || out != "# The API" {
		t.Errorf("one document: %v %q", err, out)
	}
	if got := srv.took(); len(got) != 1 || got[0] != "GET /reference?format=markdown&q=table+rows" {
		t.Errorf("asked %v", got)
	}
	srv.answers["GET /reference"] = []string{refusing(500, "broken")}
	for _, args := range [][]string{{"api"}, {"api", "-o", "markdown"}} {
		if _, _, err := run(t, args...); err == nil || err.Error() != "broken" {
			t.Errorf("%v: %v", args, err)
		}
	}
	// More than a handful get a line each: what each does, without its fields.
	many := strings.Repeat(`{"group":"Tables","method":"GET","path":"/x","summary":"lists them (newest first); more"},`, apiDetails+1)
	srv.answers["GET /reference"] = []string{`{"endpoints":[` + strings.TrimSuffix(many, ",") + `]}`}
	if out, _, err := run(t, "api", "lists"); err != nil || !strings.Contains(out, "  GET    /x\n         lists them\n") || !strings.HasSuffix(out, "\n6 routes. One in full: capiflow api \"GET /x\"\n") {
		t.Errorf("many: %v\n%s", err, out)
	}
}

// The file of the logins holds keys: nobody else may read it.
func TestLoginsAreForTheirOwner(t *testing.T) {
	file := scratch(t)
	if _, err := Save(Settings{Server: "https://capiflow.example.com", Token: "lf_ok", Workspace: "w", Context: "prod"}); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", st.Mode(), err)
	}
	t.Setenv("CAPIFLOW_CTL_CONFIG", filepath.Join(file, "below", "a-file"))
	if _, err := Save(Settings{Server: "https://capiflow.example.com", Token: "lf_ok", Context: "prod"}); err == nil {
		t.Error("saved where nothing can be written")
	}
}
