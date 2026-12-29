package ctl

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const meInShop = `{"user":{"name":"Ana","email":"ana@example.com"},"workspaces":[{"id":"` + testWorkspace + `","name":"Shop","role":"editor"}]}`

// oneLineOf is an answer of the played server, which gives one per line.
func oneLineOf(answer string) string { return strings.ReplaceAll(answer, "\n", " ") }

// someFail are the answers about a workspace where two of five workflows fail.
func someFail() map[string]string {
	return map[string]string{
		"GET /auth/me": meInShop,
		"GET ws":       `{"id":"` + testWorkspace + `","name":"Shop","role":"editor","contents":{"projects":1,"members":2,"workflows":5,"active":3,"tables":2,"rows":130,"apps":1,"connections":4,"runs":3}}`,
		"GET ws/workflows": oneLineOf(`[
			{"id":"w1","name":"Daily report","active":true,"publishedVersionId":"v3","failing":{"runs":3,"executionId":"e1","error":"Send: the mail server answered 535 Authentication failed","nextTry":"2027-01-02T12:00:00Z"}},
			{"id":"w2","name":"News","active":true,"publishedVersionId":"v1","failing":{"runs":1,"check":true,"error":"New item: no answer from news.example.com"}},
			{"id":"w3","name":"Reminders","active":true,"publishedVersionId":"v1"},{"id":"w4","name":"Old","publishedVersionId":"v2"},{"id":"w5","name":"Idea"}]`),
		"GET ws/waits": `[{"id":"i1","executionId":"e2","kind":"approval","info":{}},{"id":"i2","executionId":"e3","kind":"time","info":{}}]`,
	}
}

// status says where one is, what the workspace has and what keeps failing,
// each with the command that shows more.
func TestStatus(t *testing.T) {
	old := Version
	Version = "v0.2.0"
	defer func() { Version = old }()
	srv := play(t, someFail())
	srv.version = "v0.2.0"
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	out, errOut, err := run(t, "status")
	want := `Server:      ` + s.Context + ` (` + s.Server + `), chosen by the environment of this terminal
Version:     v0.2.0
Workspace:   Shop (your role: editor)

Workflows:   5 (3 on, 1 off, 1 draft)
Executions:  3 under way (capiflow execution); 1 waits for an answer (capiflow execution wait)
Tables:      2 (130 rows)
Apps:        1
Connections: 4

Failing (2):
  Daily report: its last 3 runs failed: Send: the mail server answered 535 Authentication failed (tried again at NEXT)
      capiflow execution logs e1
  News: its last check for news failed: New item: no answer from news.example.com
      capiflow workflow show News
`
	next := tryAgain.FindStringSubmatch(out)
	if len(next) != 2 {
		t.Fatalf("it does not say when it is tried again:\n%s", out)
	}
	if err != nil || strings.Replace(out, next[1], "NEXT", 1) != want || errOut != "" {
		t.Errorf("%v %q\n%s\nwant:\n%s", err, errOut, out, want)
	}
	if got := srv.took(); !slices.Equal(got, []string{"GET /auth/me", "GET ws", "GET ws/workflows", "GET ws/waits"}) {
		t.Errorf("asked %v", got)
	}
	// Each command it names is one.
	root := wholeTree()
	for _, l := range lines(out) {
		if _, typed, ok := strings.Cut(l, "      capiflow "); ok {
			if c, _, err := root.Find(shellWords(typed)); err != nil || c.Parent() == root {
				t.Errorf("capiflow %s is not a command: %v", typed, err)
			}
		}
	}

	srv.version = "v0.3.0"
	srv.answers["GET ws"] = []string{`{"name":"Shop","contents":{"workflows":1,"active":1,"runs":1,"tables":1,"rows":1}}`}
	srv.answers["GET ws/workflows"], srv.answers["GET ws/waits"] = []string{`[{"id":"w3","name":"Reminders","active":true,"publishedVersionId":"v1"}]`}, []string{"[]"}
	if out, errOut, err := run(t, "status"); err != nil || errOut != "" || !strings.HasSuffix(out, "\n\nWorkflows:   1 (1 on)\nExecutions:  1 under way (capiflow execution)\nTables:      1 (1 row)\n\nNo workflow is failing.\n") ||
		!strings.Contains(out, "Version:     v0.3.0; this command is v0.2.0 (update it with: capiflow local update)\n") {
		t.Errorf("all well: %v %q\n%s", err, errOut, out)
	}
	srv.version = "v0.1.0" // nothing to do here about a server that is older
	if out, _, _ := run(t, "status"); !strings.Contains(out, "Version:     v0.1.0; this command is v0.2.0\n") {
		t.Errorf("an older server:\n%s", out)
	}
	// Nothing is on: nothing to say about what fails.
	srv.answers["GET ws"], srv.answers["GET ws/workflows"] = []string{`{"name":"Shop","contents":{"workflows":2,"connections":1}}`}, []string{`[{"id":"w4","name":"Old","publishedVersionId":"v1"},{"id":"w5","name":"Older","publishedVersionId":"v1"}]`}
	if out, _, err := run(t, "status"); err != nil || !strings.HasSuffix(out, "\n\nWorkflows:   2 (2 off)\nConnections: 1\n") {
		t.Errorf("all off: %v\n%s", err, out)
	}
	srv.answers["GET ws"], srv.answers["GET ws/workflows"] = []string{`{"name":"Shop","contents":{"projects":1,"members":1}}`}, []string{"[]"}
	if out, _, err := run(t, "status"); err != nil || !strings.Contains(out, "\n\nNothing is here yet. Say what you want: capiflow assistant ask \"") || strings.Contains(out, "No workflow is failing") {
		t.Errorf("a new workspace: %v\n%s", err, out)
	}
	if _, _, err := run(t, "status", "workflow"); err == nil {
		t.Error("status takes no word")
	}
	// What cannot be read is said after what could.
	for _, what := range []string{"GET ws", "GET ws/workflows", "GET ws/waits"} {
		srv.answers["GET ws"], srv.answers["GET ws/workflows"], srv.answers["GET ws/waits"] = []string{"{}"}, []string{"[]"}, []string{"[]"}
		srv.answers[what] = []string{refusing(500, "broken")}
		if out, _, err := run(t, "status"); err == nil || err.Error() != "broken" || !strings.HasSuffix(out, "\nWorkspace:   Shop (your role: editor)\n") {
			t.Errorf("%s fails: %v\n%s", what, err, out)
		}
	}
}

// tryAgain finds when a workflow is tried again, which the zone of this
// computer decides.
var tryAgain = regexp.MustCompile(`tried again at (\d{4}-\d{2}-\d{2} \d{2}:\d{2})\)`)

// For programs: the server, the workspace and the counts, once each.
func TestStatusForPrograms(t *testing.T) {
	answers := someFail()
	answers["GET /auth/me"] = strings.Replace(meInShop, `"email"`, `"isAdmin":true,"email"`, 1)
	answers["GET /update"] = `{"current":"v0.2.0","available":true,"latest":{"version":"v0.4.0"}}`
	srv := play(t, answers)
	srv.version = "v0.2.0"
	out, errOut, err := run(t, "status", "-o", "json")
	var got struct {
		Server struct {
			Address         string `json:"server"`
			Account, Latest string
			Reachable       bool
			Workspaces      []any
		}
		Workspace struct{ Name, Role string }
		CLI       struct{ Version string }
		Contents  map[string]int
		Off       int
		Drafts    int
		Waiting   int
		Failing   []struct {
			ID, Name, ExecutionID, Error, More string
			Runs                               int
			Check                              bool
		}
	}
	if err != nil || errOut != "" || json.Unmarshal([]byte(out), &got) != nil {
		t.Fatalf("%v %q\n%s", err, errOut, out)
	}
	if !got.Server.Reachable || got.Server.Account != "ana@example.com" || got.Server.Latest != "v0.4.0" || len(got.Server.Workspaces) != 0 || got.Workspace.Name != "Shop" ||
		got.CLI.Version != Version || got.Contents["workflows"] != 5 || got.Off != 1 || got.Drafts != 1 || got.Waiting != 1 || len(got.Failing) != 2 {
		t.Errorf("%+v\n%s", got, out)
	} else if f := got.Failing[0]; f.ID != "w1" || f.Name != "Daily report" || f.ExecutionID != "e1" || f.Runs != 3 || f.More != "capiflow execution logs e1" || !got.Failing[1].Check {
		t.Errorf("failing: %+v", got.Failing)
	}
	if out, _, err := run(t, "status", "-o", "yaml"); err != nil || !strings.Contains(out, "workspace:\n") || !strings.Contains(out, "failing:\n") {
		t.Errorf("yaml: %v\n%s", err, out)
	}
	if out, _, _ := run(t, "status"); !strings.Contains(out, "v0.4.0 is out (capiflow admin update)") {
		t.Errorf("a release that is out:\n%s", out)
	}
	if _, _, err := run(t, "status", "-o", "xml"); err == nil || !strings.Contains(err.Error(), `unknown output "xml"`) {
		t.Errorf("-o xml: %v", err)
	}
}

// When the server does not answer, or not as it should, status still says
// which one is in use, and fails.
func TestStatusOfAServerThatDoesNotAnswer(t *testing.T) {
	scratch(t)
	if _, err := Save(Settings{Server: "http://127.0.0.1:1", Token: "lf_ok", Workspace: "w", Context: "prod"}); err != nil {
		t.Fatal(err)
	}
	out, _, err := run(t, "status")
	if out != "Server:      prod (http://127.0.0.1:1)\n" || err == nil || !strings.Contains(err.Error(), "cannot reach http://127.0.0.1:1") {
		t.Errorf("%v\n%s", err, out)
	}
	out, _, err = run(t, "status", "-o", "json")
	var got struct {
		Server struct {
			Name, Error string
			Reachable   bool
		}
		Contents any
	}
	if err == nil || json.Unmarshal([]byte(out), &got) != nil || got.Server.Name != "prod" || got.Server.Error != "unreachable" || got.Server.Reachable || got.Contents != nil {
		t.Errorf("json: %v\n%s", err, out)
	}
	for name, c := range map[string]struct {
		me, contents, workspace string
		out, err                string
	}{
		"the key is refused":      {me: refusing(401, "x"), out: "Server:      ", err: "run capiflow login again"},
		"its answer is a failure": {me: meInShop, contents: refusing(500, "the database is locked"), out: "Workspace:   Shop (your role: editor)\n", err: "the database is locked"},
		"no workspace":            {me: `{"user":{"name":"Ana"}}`, workspace: "-", out: "Workspace:   none yet: capiflow workspace create NAME\n"},
		"several workspaces": {me: `{"user":{},"workspaces":[{"id":"a","name":"Shop"},{"id":"b","name":"Bakery"}]}`, workspace: "-",
			out: "Workspace:   none chosen: capiflow use NAME (yours: Shop, Bakery)\n"},
		"a workspace that is not there": {me: meInShop, workspace: "Garden", out: "Workspace:   none chosen", err: `no workspace named "Garden" in `},
		"paused":                        {me: strings.Replace(meInShop, "{", `{"paused":true,`, 1), contents: "{}", out: "Paused:      it starts nothing by itself"},
	} {
		answers := map[string]string{"GET /auth/me": c.me, "GET ws/workflows": "[]", "GET ws/waits": "[]"}
		if c.contents != "" {
			answers["GET ws"] = c.contents
		}
		play(t, answers)
		if c.workspace != "" {
			t.Setenv("CAPIFLOW_WORKSPACE", strings.Trim(c.workspace, "-"))
		}
		out, _, err := run(t, "status")
		if (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) || !strings.Contains(out, c.out) {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	scratch(t)
	if _, _, err := run(t, "status"); err == nil || !strings.Contains(err.Error(), "not logged in: run capiflow login URL") {
		t.Errorf("nobody signed in: %v", err)
	}
}
