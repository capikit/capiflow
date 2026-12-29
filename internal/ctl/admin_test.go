package ctl

import (
	"reflect"
	"strings"
	"testing"
)

// The accounts, invites and keys of the server.
func TestAccounts(t *testing.T) {
	const ana = `{"id":"u1","name":"Ana","email":"ana@example.com","isAdmin":true,"createdAt":"2026-12-01T12:00:00Z"}`
	srv := play(t, map[string]string{
		"GET /users":                 `[` + ana + `,{"id":"u2","name":"Office","email":"office@example.com","disabledAt":"2026-12-02T12:00:00Z","createdAt":"2026-12-01T12:00:00Z"}]`,
		"GET /users/ana@example.com": `{"user":` + ana + `,"workspaces":[{"id":"w1","name":"Shop","role":"owner"}]}`, "PATCH /users/ana@example.com": `{}`,
		"POST /users/ana@example.com/signout": `{}`, "DELETE /invites/i1": `{}`,
		"GET /invites":  `[{"id":"i1","label":"Ana","expiresAt":"2099-01-01T12:00:00Z","createdAt":"2026-12-01T12:00:00Z"},{"id":"i2","label":"Office","usedAt":"2026-12-02T12:00:00Z","usedBy":"office@example.com","createdAt":"2026-12-01T12:00:00Z"},{"id":"i3","label":"nobody","expiresAt":"2020-01-01T00:00:00Z","createdAt":"2026-12-01T12:00:00Z"}]`,
		"GET /api-keys": `[{"name":"laptop","prefix":"lf_1a2b3c","scopes":["api"],"lastUsedAt":"2026-12-02T12:00:00Z","createdAt":"2026-12-01T12:00:00Z"},{"name":"agent","prefix":"lf_9f8e7d","scopes":["mcp"],"readOnly":true,"createdAt":"2026-12-01T12:00:00Z"}]`})
	for args, want := range map[string]string{
		"admin user":                      "EMAIL NAME ADMIN STATE LAST SIGN-IN CREATED ana@example.com Ana yes active - 2026-12-01 office@example.com Office no disabled - 2026-12-01",
		"admin user show ana@example.com": "Ana <ana@example.com> administrator: yes state: active last sign-in: - created: 2026-12-01 workspaces: Shop (owner)",
		"admin invite":                    "ID FOR STATE CREATED i1 Ana open until 2099-01-01 2026-12-01 i2 Office used by office@example.com 2026-12-01 i3 nobody expired 2026-12-01",
		"admin invite delete i1":          "Invite cancelled.",
		"key":                             "NAME STARTS WITH FOR READ ONLY LAST USED CREATED laptop lf_1a2b3c… api no 2026-12-02 2026-12-01 agent lf_9f8e7d… mcp yes never 2026-12-01",

		"admin user signout ana@example.com": "ana@example.com was signed out everywhere.",
	} {
		if out, _, err := run(t, strings.Fields(args)...); err != nil || flat(out) != want {
			t.Errorf("capiflow %s: %v\n%s\nwant %s", args, err, flat(out), want)
		}
	}
	if out, _, err := run(t, "admin", "user", "show", "ana@example.com", "-o", "json"); err != nil || !strings.Contains(out, `"workspaces": [`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	for args, want := range map[string]struct {
		out  string
		sent map[string]any
	}{
		"disable":                         {"ana@example.com is disabled.\n", map[string]any{"disabled": true}},
		"enable":                          {"ana@example.com can sign in again.\n", map[string]any{"disabled": false}},
		"edit --name Ana":                 {"Updated ana@example.com.\n", map[string]any{"name": "Ana"}},
		"edit --email office@example.com": {"Updated ana@example.com.\n", map[string]any{"email": "office@example.com"}},
	} {
		out, _, err := run(t, append([]string{"admin", "user"}, append(strings.Fields(args), "ana@example.com")...)...)
		if got := srv.sent(t, "PATCH /users/ana@example.com"); err != nil || out != want.out || !reflect.DeepEqual(got, want.sent) {
			t.Errorf("%s: %q %v, sent %v", args, out, err, got)
		}
	}
	if _, _, err := run(t, "admin", "user", "edit", "ana@example.com"); err == nil || err.Error() != "nothing to change: use --name or --email" {
		t.Errorf("nothing to change: %v", err)
	}
	refused := refusing(403, "only administrators of the server")
	for what, args := range map[string]string{"GET /users": "admin user", "GET /users/ana@example.com": "admin user show ana@example.com", "PATCH /users/ana@example.com": "admin user disable ana@example.com",
		"POST /users/ana@example.com/signout": "admin user signout ana@example.com", "GET /invites": "admin invite", "DELETE /invites/i1": "admin invite delete i1", "GET /api-keys": "key",
		"GET /manifests": "admin manifest", "GET /capibox": "admin capibox", "GET /backups": "admin backup", "POST /backups": "admin backup create", "DELETE /backups/b": "admin backup delete b",
		"GET /backups/b": "admin backup download b", "GET /audit": "admin audit"} {
		play(t, map[string]string{what: refused})
		if _, _, err := run(t, strings.Fields(args)...); err == nil || !strings.HasPrefix(err.Error(), "not allowed: only administrators of the server") {
			t.Errorf("capiflow %s, not allowed: %v", args, err)
		}
	}
}

func TestManifestFolder(t *testing.T) {
	srv := play(t, map[string]string{"GET /manifests": `{"enabled":true,"dir":"/opt/capiflow/data/manifests","files":[
		{"path":"report.yaml","workspace":"Shop","status":"applied","messages":["created the table rates","created and published the workflow Daily report"],"appliedAt":"2026-12-01T12:00:00Z"},
		{"path":"Bakery/oven.yaml","workspace":"Bakery","status":"failed","messages":["x"],"error":"steps.send: unknown type","appliedAt":"2026-12-01T12:00:00Z"}]}`})
	srv.answers["GET /manifests"] = []string{oneLineOf(strings.Join(srv.answers["GET /manifests"], " "))}
	out, _, err := run(t, "admin", "manifest")
	if text := flat(out); err != nil || !strings.Contains(text, "FILE WORKSPACE STATUS WHEN RESULT report.yaml Shop applied 2026-12-01") || !strings.Contains(text, " created the table rates; created and published the workflow Daily report Bakery/oven.yaml Bakery failed") ||
		!strings.HasSuffix(text, " steps.send: unknown type Folder: /opt/capiflow/data/manifests") {
		t.Errorf("%v\n%s", err, out)
	}
	srv.answers["GET /manifests"] = []string{`{"enabled":false}`}
	if out, _, err := run(t, "admin", "manifest"); err != nil || out != "The manifests folder is turned off (manifests.dir: off).\n" {
		t.Errorf("turned off: %v %q", err, out)
	}
}

// The capibox of the whole server.
func TestCapiboxCommands(t *testing.T) {
	const (
		none = `{"url":"","hasKey":false,"code":"docker"}`
		box  = `{"url":"https://box.example.com:7171","workspace":"Shop","container":"flow","hasKey":true,"from":"panel","state":"ok","version":"v0.2.0","code":"capibox"}`
	)
	srv := play(t, map[string]string{"GET /capibox": none + "\n" + none + "\n" + box, "PUT /capibox": box, "DELETE /capibox": "204 "})
	if out, _, err := run(t, "admin", "capibox"); err != nil || flat(out) != "Capibox: none (link one: capiflow admin capibox set URL) Code in other languages: runs on Docker" {
		t.Errorf("none: %v\n%s", err, out)
	}
	// The key is asked for, and never shown.
	atTerminal(t, " lf_box ")
	out, errOut, err := run(t, "admin", "capibox", "set", "https://box.example.com:7171", "--capibox-workspace", "Shop", "--container", "flow")
	want := "Address: https://box.example.com:7171 Workspace: Shop API key: saved This capiflow: runs there, in the container flow State: it works (capibox v0.2.0) Code in other languages: runs on the capibox"
	if err != nil || flat(out) != want || !strings.HasPrefix(errOut, "→ ") || !strings.HasSuffix(errOut, "API key: \n") || strings.Contains(out+errOut, "lf_box") {
		t.Errorf("linked: %v\n%s\n%q", err, out, errOut)
	}
	if got := srv.sent(t, "PUT /capibox"); !reflect.DeepEqual(got, map[string]any{"url": "https://box.example.com:7171", "workspace": "Shop", "container": "flow", "apiKey": "lf_box"}) {
		t.Errorf("sent %v", got)
	}
	// What is left out stays: no question, and nothing about it is sent.
	noTerminal(t)
	if _, _, err := run(t, "admin", "capibox", "set", "--capibox-workspace", ""); err != nil || !reflect.DeepEqual(srv.sent(t, "PUT /capibox"), map[string]any{"workspace": ""}) {
		t.Errorf("another workspace: %v, sent %v", err, srv.sent(t, "PUT /capibox"))
	}
	if _, _, err := run(t, "admin", "capibox", "set", "https://box.example.com:7171/"); err != nil || !reflect.DeepEqual(srv.sent(t, "PUT /capibox"), map[string]any{"url": "https://box.example.com:7171/"}) {
		t.Errorf("the same address: %v, sent %v", err, srv.sent(t, "PUT /capibox"))
	}
	typeIn(t, "lf_new\n")
	if _, _, err := run(t, "admin", "capibox", "set", "https://other.example.com", "--key-stdin"); err != nil || !reflect.DeepEqual(srv.sent(t, "PUT /capibox"), map[string]any{"url": "https://other.example.com", "apiKey": "lf_new"}) {
		t.Errorf("a key from a script: %v, sent %v", err, srv.sent(t, "PUT /capibox"))
	}
	srv.took()
	for want, args := range map[string]string{
		"nothing to change: give the address, --capibox-workspace": "set",
		"API key": "set https://other.example.com", // nobody to ask
	} {
		if _, _, err := run(t, append([]string{"admin", "capibox"}, strings.Fields(args)...)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
	if got := srv.took(); strings.Contains(strings.Join(got, " "), "PUT") {
		t.Errorf("it was changed anyway: %v", got)
	}
	if out, _, err := run(t, "admin", "capibox", "show", "-o", "json"); err != nil || !strings.Contains(out, `"hasKey": true`) || !strings.Contains(out, `"code": "capibox"`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}

	srv.answers["POST /capibox/test"] = []string{`{"version":"v0.2.0","workspace":"Shop"}`, refusing(502, "the key was refused")}
	if out, _, err := run(t, "admin", "capibox", "test"); err != nil || out != "The capibox at https://box.example.com:7171 works (version v0.2.0, workspace Shop).\n" {
		t.Errorf("tried: %v %q", err, out)
	}
	if _, _, err := run(t, "admin", "capibox", "test"); err == nil || err.Error() != "the capibox at https://box.example.com:7171 does not work: the key was refused" {
		t.Errorf("one that does not work: %v", err)
	}
	// One of the server's own settings that does not work, and a link that
	// cannot be read any more.
	srv.answers["GET /capibox"] = []string{`{"url":"https://box.example.com:7171","from":"config","state":"error","message":"no answer","code":""}`, `{"url":"","state":"error","message":"make the link again","code":""}`}
	out, _, err = run(t, "admin", "capibox")
	if err != nil || !strings.Contains(flat(out), "Workspace: the only one its key opens API key: none Set in: the server's own settings") || !strings.Contains(out, "it does not work: no answer") || !strings.Contains(out, "does not run here: only JavaScript does") {
		t.Errorf("one that does not work: %v\n%s", err, out)
	}
	if out, _, err := run(t, "admin", "capibox"); err != nil || !strings.HasPrefix(flat(out), "Capibox: make the link again Code") {
		t.Errorf("a link that cannot be read: %v\n%s", err, out)
	}
	srv.answers["GET /capibox"], srv.answers["PUT /capibox"] = []string{box}, []string{refusing(409, "it is set in the server's configuration")}
	if _, _, err := run(t, "admin", "capibox", "set", "--capibox-workspace", "x"); err == nil || err.Error() != "it is set in the server's configuration" {
		t.Errorf("set in the configuration: %v", err)
	}

	atTerminal(t, "n", "y")
	if _, errOut, err := run(t, "admin", "capibox", "remove"); err == nil || !strings.Contains(errOut, "Take the link to the capibox at https://box.example.com:7171 away from the server http://127.0.0.1:") {
		t.Errorf("not confirmed: %v %q", err, errOut)
	}
	if out, _, err := run(t, "admin", "capibox", "remove"); err != nil || out != "The server is no longer linked to the capibox at https://box.example.com:7171.\n" {
		t.Errorf("removed: %v %q", err, out)
	}
	srv.answers["DELETE /capibox"] = []string{refusing(409, "it is set in the server's configuration")}
	if _, _, err := run(t, "admin", "capibox", "remove", "--yes"); err == nil {
		t.Error("removed what the configuration sets")
	}
	srv.answers["GET /capibox"] = []string{none}
	if out, _, err := run(t, "admin", "capibox", "remove"); err != nil || out != "This server is linked to no capibox.\n" {
		t.Errorf("nothing to remove: %v %q", err, out)
	}
	for _, args := range []string{"test", "set --capibox-workspace Shop"} {
		if _, _, err := run(t, append([]string{"admin", "capibox"}, strings.Fields(args)...)...); err == nil || !strings.Contains(err.Error(), "is linked to no capibox") {
			t.Errorf("%s, with none: %v", args, err)
		}
	}
	srv.answers["GET /capibox"] = []string{refusing(403, "only administrators of the server")}
	for _, args := range []string{"set https://box.example.com", "test", "remove"} {
		if _, _, err := run(t, append([]string{"admin", "capibox"}, strings.Fields(args)...)...); err == nil || !strings.HasPrefix(err.Error(), "not allowed") {
			t.Errorf("%s: %v", args, err)
		}
	}
}
