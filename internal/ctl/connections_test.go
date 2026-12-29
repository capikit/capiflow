package ctl

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	someTypes = `[{"name":"capibox","displayName":"Capibox","tests":true,"fields":[{"name":"url","label":"Address","type":"string","required":true,"description":"Where it is"},{"name":"apiKey","label":"API key","type":"string","required":true,"secret":true},{"name":"workspace","type":"string"}]},` +
		`{"name":"mail","displayName":"Mail server","fields":[{"name":"host","label":"Server","required":true},{"name":"port","label":"Port","required":true,"default":587},{"name":"password","label":"Password","required":true,"secret":true,"default":"x"}]},` +
		`{"name":"calendar","displayName":"Calendar","fields":[{"name":"clientId","label":"Client ID"}],"oauth":{}},{"name":"empty","displayName":"Empty"}]`
	twoConnections = `[{"id":"c1","name":"box","type":"capibox","updatedAt":"2026-12-01T12:00:00Z"},{"id":"c2","name":"Team calendar","type":"calendar","updatedAt":"2026-12-01T12:00:00Z"}]`
)

func TestConnections(t *testing.T) {
	answers := map[string]string{"GET ws/credentials": twoConnections, "GET /credential-types": someTypes,
		"GET ws/credentials/c1":       `{"credential":{"id":"c1","name":"box","type":"capibox","updatedAt":"2026-12-01T12:00:00Z"},"fields":{"url":"https://box.example.com:7171","apiKey":"********"},"uses":[{"workflow":"Daily report","steps":["Build","Send"]}]}`,
		"GET ws/credentials/c2":       strings.Join([]string{`{"credential":{"id":"c2","name":"Team calendar","type":"calendar"},"oauth":{"connected":false}}`, `{"credential":{"id":"c2","name":"Team calendar","type":"calendar"},"oauth":{"connected":true,"renews":true}}`, `{"credential":{"id":"c2","name":"Team calendar","type":"calendar"},"oauth":{"connected":true}}`}, "\n"),
		"POST ws/credentials/c1/test": "{}", "DELETE ws/credentials/c1": "204 ", "DELETE ws/credentials/c2": "204 ", "DELETE ws/credentials/c2/oauth": "204 "}
	srv := play(t, answers)
	if out, _, err := run(t, "connection"); err != nil || flat(out) != "NAME TYPE CHANGED box capibox 2026-12-01 Team calendar calendar 2026-12-01" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "connection", "types"); err != nil || flat(out) != "TYPE NAME FIELDS capibox Capibox url! apiKey!* workspace mail Mail server host! port! password!* calendar Calendar clientId empty Empty -" {
		t.Errorf("types: %v\n%s", err, out)
	}
	if out, _, err := run(t, "connection", "types", "Mail server"); err != nil || flat(out) != "FIELD LABEL REQUIRED SECRET DEFAULT DESCRIPTION host Server yes no - - port Port yes no 587 - password Password yes yes - -" {
		t.Errorf("one type: %v\n%s", err, out)
	}
	if out, _, err := run(t, "connection", "show", "box"); err != nil || flat(out) != "Name: box Id: c1 Type: capibox Changed: 2026-12-01 apiKey: ******** url: https://box.example.com:7171 Used by: Daily report: Build, Send" {
		t.Errorf("show: %v\n%s", err, out)
	}
	for _, want := range []string{"Account: not connected: capiflow connection connect \"Team calendar\"", "Account: connected; the server renews the access by itself", "Account: connected; connect it again when the access ends"} {
		if out, _, err := run(t, "connection", "show", "c2"); err != nil || !strings.HasSuffix(flat(out), want) {
			t.Errorf("show one of an account: %v\n%s\nwant: %s", err, out, want)
		}
	}
	if out, _, err := run(t, "connection", "test", "box"); err != nil || out != "\"box\" works.\n" {
		t.Errorf("test: %v %q", err, out)
	}
	if out, _, err := run(t, "connection", "disconnect", "Team calendar"); err != nil || out != "Disconnected \"Team calendar\".\n" {
		t.Errorf("disconnect: %v %q", err, out)
	}
	atTerminal(t, "box", "no")
	srv.took()
	out, errOut, err := run(t, "connection", "delete", "box")
	if err != nil || out != "Deleted connection \"box\".\n" || !strings.Contains(errOut, "These steps use it, and do not work without it:\n  Daily report: Build, Send\n") {
		t.Errorf("delete: %v %q %q", err, out, errOut)
	}
	if got := srv.took(); got[len(got)-1] != "DELETE ws/credentials/c1?confirm=1" {
		t.Errorf("it asked %v", got)
	}
	checkRefusals(t, "connection", map[string]string{"delete c2": "nothing was deleted", "delete Nope": `no connection named "Nope" (capiflow connection lists them)`, "show Nope": `no connection named "Nope"`, "test Nope": `no connection named "Nope"`, "disconnect Nope": `no connection named "Nope"`, "connect Nope": `no connection named "Nope"`, "types nope": `no type of connection named "nope"`})
	checkBroken(t, answers, "connection", map[string]string{"": "GET ws/credentials", "types": "GET /credential-types", "types mail": "GET /credential-types", "show box": "GET ws/credentials/c1", "test box": "POST ws/credentials/c1/test", "disconnect c2": "DELETE ws/credentials/c2/oauth", "delete box": "GET ws/credentials/c1", "delete box --yes": "DELETE ws/credentials/c1"})
}

// A secret is asked for, piped in or read from a file; one typed in the command
// is taken, with a warning. It is never printed.
func TestCreateAConnection(t *testing.T) {
	const post = "POST ws/credentials"
	answers := map[string]string{"GET /credential-types": someTypes, post: `{"id":"c9","name":"new","type":"capibox"}`}
	srv := play(t, answers)
	create := func(args string) (out, errOut string, sent map[string]any) {
		t.Helper()
		out, errOut, err := run(t, append([]string{"connection", "create", "new"}, shellWords(args)...)...)
		if err != nil {
			t.Fatalf("create new %s: %v", args, err)
		}
		if strings.Contains(out+errOut, "secret-1") {
			t.Errorf("create new %s shows the secret:\n%s%s", args, out, errOut)
		}
		return out, errOut, srv.sent(t, post)
	}
	box := map[string]any{"name": "new", "type": "capibox", "data": map[string]any{"url": "https://box.example.com:7171", "apiKey": "secret-1"}}

	// At a terminal, what is required and left out is asked for.
	atTerminal(t, "https://box.example.com:7171", "secret-1")
	out, errOut, sent := create("--type capibox")
	if !reflect.DeepEqual(sent, box) || out != "Created connection \"new\" (capibox).\nTry it: capiflow connection test new\n" || !strings.HasPrefix(errOut, "→ ") || !strings.HasSuffix(errOut, "\nAddress (url): API key (apiKey): \n") {
		t.Errorf("asked: sent %v\n%s\n%q", sent, out, errOut)
	}
	atTerminal(t, "secret-1", "Shop")
	if _, _, sent := create("--type Capibox --set url=https://box.example.com:7171 --ask apiKey --ask workspace"); !reflect.DeepEqual(sent["data"], map[string]any{"url": "https://box.example.com:7171", "apiKey": "secret-1", "workspace": "Shop"}) {
		t.Errorf("--ask: sent %v", sent)
	}
	// In a script, nobody is asked.
	noTerminal(t)
	typeIn(t, "secret-1\n")
	if _, errOut, sent := create("--type capibox --set url=https://box.example.com:7171 --set-stdin apiKey"); !reflect.DeepEqual(sent, box) || strings.Contains(errOut, "warning") {
		t.Errorf("--set-stdin: sent %v, said %q", sent, errOut)
	}
	file := filepath.Join(inFolder(t, map[string]string{"box.yaml": "url: https://old.example.com\napiKey: secret-1\n", "list.yaml": "- a\n"}), "box.yaml")
	if _, _, sent := create("--type capibox -f " + file + " --set url=https://box.example.com:7171"); !reflect.DeepEqual(sent, box) {
		t.Errorf("-f: sent %v", sent)
	}
	if _, errOut, sent := create("--type capibox --set url=https://box.example.com:7171 --set apiKey=secret-1"); !reflect.DeepEqual(sent, box) || !strings.Contains(errOut, "warning: the shell's history keeps the apiKey typed with --set; next time leave it out to be asked, or use --set-stdin apiKey\n") {
		t.Errorf("--set of a secret: sent %v, said %q", sent, errOut)
	}
	// What has a usual value takes it, and says so; a secret never has one.
	typeIn(t, "secret-1")
	if _, errOut, sent := create("--type mail --set host=mail.example.com --set-stdin password"); !reflect.DeepEqual(sent["data"], map[string]any{"host": "mail.example.com", "port": 587.0, "password": "secret-1"}) || !strings.Contains(errOut, "Port (port): 587 (the usual one; another with --set port=...)\n") {
		t.Errorf("a usual value: sent %v, said %q", sent, errOut)
	}
	if out, _, _ := create("--type calendar"); !strings.HasSuffix(out, "\nConnect it to an account: capiflow connection connect new\n") {
		t.Errorf("one of an account: %q", out)
	}

	srv.took()
	checkRefusals(t, "connection create new", map[string]string{
		"":                                       `required flag(s) "type" not set`,
		"--type nope":                            `no type of connection named "nope" (capiflow connection types lists them)`,
		"--type capibox":                         "there is no terminal to ask on for the Address (url): give it with --set url=VALUE",
		"--type capibox --set url=x":             "there is no terminal to ask on for the API key (apiKey): --set-stdin apiKey < FILE reads it from a file",
		"--type capibox --set nope=x":            `a connection of type capibox has no field "nope" (capiflow connection types capibox lists them)`,
		"--type capibox --set-stdin nope":        `has no field "nope"`,
		"--type capibox --ask nope":              `has no field "nope"`,
		"--type capibox --set url":               `"url": use KEY=VALUE`,
		"--type capibox -f - --set-stdin apiKey": "standard input is the file (-f -)",
		"--type capibox -f nowhere.yaml":         "nowhere.yaml",
		"--type capibox -f " + filepath.Join(filepath.Dir(file), "list.yaml"): "the file must have FIELD: VALUE pairs",
	})
	typeIn(t, "\n")
	checkRefusals(t, "connection create new", map[string]string{"--type capibox --set url=x --set-stdin apiKey": "standard input has no apiKey in it"})
	atTerminal(t)
	checkRefusals(t, "connection create new", map[string]string{"--type capibox --set url=x": "no API key (apiKey) was typed: nothing was changed"})
	if got := strings.Join(srv.took(), " "); strings.Contains(got, "POST") {
		t.Errorf("it was created anyway: %s", got)
	}
	checkBroken(t, answers, "connection create new", map[string]string{"--type calendar": post, "--type empty": "GET /credential-types"})
}

func TestEditAConnection(t *testing.T) {
	const patch = "PATCH ws/credentials/c1"
	answers := map[string]string{"GET ws/credentials": twoConnections, "GET /credential-types": someTypes, patch: "{}"}
	srv := play(t, answers)
	// Nothing that was left out is asked for.
	noTerminal(t)
	checkChanges(t, srv, "connection", []change{
		{"edit box --set url=https://new.example.com", patch, map[string]any{"name": "", "data": map[string]any{"url": "https://new.example.com"}}, "Updated connection \"box\" (url).\n"},
		{"edit box --name main", patch, map[string]any{"name": "main"}, "Updated connection \"box\" (name).\n"},
	})
	typeIn(t, "secret-1\n")
	checkChanges(t, srv, "connection", []change{{"edit box --name main --set workspace=Shop --set-stdin apiKey", patch, map[string]any{"name": "main", "data": map[string]any{"workspace": "Shop", "apiKey": "secret-1"}}, "Updated connection \"box\" (name, apiKey, workspace).\n"}})
	atTerminal(t, "secret-1")
	checkChanges(t, srv, "connection", []change{{"edit box --ask apiKey", patch, map[string]any{"name": "", "data": map[string]any{"apiKey": "secret-1"}}, "Updated connection \"box\" (apiKey).\n"}})
	noTerminal(t)
	checkRefusals(t, "connection", map[string]string{"edit box": "nothing to change: use --name, --set, --ask, --set-stdin or -f", "edit Nope --name x": `no connection named "Nope"`, "edit box --ask apiKey": "there is no terminal to ask on for the API key (apiKey)", "edit box --set nope=1": `has no field "nope"`})
	checkBroken(t, answers, "connection", map[string]string{"edit box --name x": patch, "edit box --name y": "GET /credential-types"})
}

func TestConnectAnAccount(t *testing.T) {
	quickly(t)
	const get, start = "GET ws/credentials/c2", "POST ws/credentials/c2/oauth/start"
	at := func(connected, day string) string {
		return `{"credential":{"id":"c2","name":"Team calendar"},"oauth":{"connected":` + connected + `,"connectedAt":` + day + `}}`
	}
	answers := map[string]string{"GET ws/credentials": twoConnections, start: `{"url":"https://accounts.example.com/authorize","redirectUri":"http://192.0.2.10:7272/oauth/callback"}`,
		get: strings.Join([]string{at("true", `"2026-12-01T12:00:00Z"`), at("true", `"2026-12-01T12:00:00Z"`), at("true", `"2026-12-02T12:00:00Z"`)}, "\n")}
	srv := play(t, answers)
	s, _ := Load()
	addresses := "Callback address, to register at the service: http://192.0.2.10:7272/oauth/callback\n\nOpen this address in a browser and give access:\n\nhttps://accounts.example.com/authorize\n\n"
	checkChanges(t, srv, "connection", []change{
		{`connect "Team calendar"`, start, map[string]any{"origin": s.Server}, addresses + "Waiting for the account...\nConnected \"Team calendar\".\n"},
		{"connect c2 --no-wait", start, map[string]any{"origin": s.Server}, addresses},
	})
	checkRefusals(t, "connection", map[string]string{"connect c2 --timeout 10ms": "the account was not connected in 10ms; run the command again when you are ready"})
	checkBroken(t, answers, "connection", map[string]string{"connect c2": get, "connect c2 --no-wait": start})
	answers[get] = at("false", "null") + "\n" + refusing(500, "broken")
	play(t, answers)
	checkRefusals(t, "connection", map[string]string{"connect c2": "broken"})

	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	is := func(connected bool, when *time.Time) (x wholeConnection) {
		x.OAuth = &struct {
			Connected   bool       `json:"connected"`
			Renews      bool       `json:"renews"`
			ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
			ConnectedAt *time.Time `json:"connectedAt,omitempty"`
		}{Connected: connected, ConnectedAt: when}
		return x
	}
	if (wholeConnection{}).connectedAfter(wholeConnection{}) || is(false, &day).connectedAfter(wholeConnection{}) || !is(true, &day).connectedAfter(is(false, nil)) || is(true, &day).connectedAfter(is(true, &day)) {
		t.Error("an account connected since")
	}
}

// Too much on standard input is refused: half of it must not pass for all.
func TestStandardInputHasALimit(t *testing.T) {
	typeIn(t, strings.Repeat("x", maxInput+1))
	if _, err := readInput("-"); err == nil || err.Error() != "standard input has more than 8 MB, the most this command takes" {
		t.Errorf("%v", err)
	}
	f, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = old }()
	if _, err := readStdin(); err == nil || !strings.HasPrefix(err.Error(), "read standard input: ") {
		t.Errorf("%v", err)
	}
	if _, err := pipedSecret("API key"); err == nil {
		t.Error("a secret out of nothing")
	}
}
