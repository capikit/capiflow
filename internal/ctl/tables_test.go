package ctl

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	ratesTable   = `{"name":"rates","projectId":"p1","folderId":"f2","rows":2,"updatedAt":"2026-12-01T12:00:00Z","columns":[{"name":"day","type":"date"},{"name":"usd","type":"number"}]}`
	clientsTable = `{"name":"clients","rows":0,"updatedAt":"2026-12-01T12:00:00Z","columns":[{"name":"name","type":"text"}]}`
)

func TestTables(t *testing.T) {
	const rates = "PATCH ws/tables/rates"
	answers := map[string]string{"GET ws/tables": "[" + clientsTable + "," + ratesTable + "]", "GET ws/tables/rates": ratesTable, "GET ws/tables/clients": clientsTable, "GET ws/tables/nope": refusing(404, "no such table"),
		"GET ws/projects": twoProjects, "GET ws/projects/p1": inBilling, "GET ws/projects/p2": `{"project":{"id":"p2","name":"Old"}}`,
		"POST ws/tables": "201 {}", rates: "{}", "PATCH ws/tables/clients": "{}", "DELETE ws/tables/rates": "204 ", "DELETE ws/tables/clients": "204 "}
	srv := play(t, answers)
	if out, _, err := run(t, "table"); err != nil || flat(out) != "NAME PROJECT FOLDER ROWS COLUMNS CHANGED clients - - 0 1 2026-12-01 rates Billing Reports/Daily 2 2 2026-12-01" {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	for args, want := range map[string]string{"--project Billing": "?project=Billing", "ls --project none -o json": "?project=none"} {
		if _, _, err := run(t, append([]string{"table"}, strings.Fields(args)...)...); err != nil || srv.took()[0] != "GET ws/tables"+want {
			t.Errorf("table %s: %v", args, err)
		}
	}
	if out, _, err := run(t, "table", "show", "rates"); err != nil || out != "Table:   rates (2 rows)\nProject: Billing/Reports/Daily\nChanged: 2026-12-01\n\nCOLUMN  TYPE\nday     date\nusd     number\n" {
		t.Errorf("show: %v\n%s", err, out)
	}
	if out, _, err := run(t, "table", "show", "clients"); err != nil || !strings.Contains(out, "\nProject: -\n") {
		t.Errorf("show one in no project: %v\n%s", err, out)
	}
	if out, _, err := run(t, "table", "show", "rates", "-o", "json"); err != nil || !strings.Contains(out, `"folderId": "f2"`) {
		t.Errorf("show for programs: %v\n%s", err, out)
	}
	column := func(name, kind string) map[string]any { return map[string]any{"name": name, "type": kind} }
	checkChanges(t, srv, "table", []change{
		{"create news", "POST ws/tables", map[string]any{"name": "news", "columns": []any{}, "projectId": "", "folderId": ""}, "Created table \"news\".\n"},
		{"create news --column title --column seen:date --project Billing --folder Reports", "POST ws/tables", map[string]any{"name": "news", "columns": []any{column("title", "text"), column("seen", "date")}, "projectId": "p1", "folderId": "f1"}, "Created table \"news\".\n"},
		{"edit rates --add source --add eur:number --rename usd=dollar --drop day", rates, map[string]any{"add": []any{column("source", "text"), column("eur", "number")}, "rename": map[string]any{"usd": "dollar"}, "drop": []any{"day"}}, "Updated table \"rates\".\n"},
		{"move rates --root", rates, map[string]any{"projectId": "p1", "folderId": ""}, "Moved table \"rates\".\n"},
		{"move rates --folder Old", rates, map[string]any{"projectId": "p1", "folderId": "f3"}, "Moved table \"rates\".\n"},
		{"move rates --project Old", rates, map[string]any{"projectId": "p2", "folderId": ""}, "Moved table \"rates\".\n"},
		{"move clients --project Billing --folder Reports/Daily", "PATCH ws/tables/clients", map[string]any{"projectId": "p1", "folderId": "f2"}, "Moved table \"clients\".\n"},
		{"move rates --no-project", rates, map[string]any{"projectId": "", "folderId": ""}, "Moved table \"rates\".\n"},
	})
	atTerminal(t, "rates", "yes")
	if out, errOut, err := run(t, "table", "delete", "rates"); err != nil || out != "Deleted table \"rates\".\n" || !strings.Contains(errOut, "The table rates has 2 rows.\n") {
		t.Errorf("delete: %v %q %q", err, out, errOut)
	}
	if out, errOut, err := run(t, "table", "delete", "clients", "--yes"); err != nil || out != "Deleted table \"clients\".\n" || strings.Contains(errOut, "has 0 rows") {
		t.Errorf("delete an empty one: %v %q %q", err, out, errOut)
	}
	srv.took()
	checkRefusals(t, "table", map[string]string{
		"show nope": "no such table", "delete nope": "no such table", "delete rates": "nothing was deleted",
		"create news --folder Reports":          "a folder needs its project: add --project",
		"create news --project Nope":            `no project named "Nope"`,
		"edit rates":                            "nothing to change: use --add, --rename or --drop",
		"edit rates --rename usd":               `"usd": use KEY=VALUE`,
		"move rates":                            "say where: --project, --folder, --root or --no-project",
		"move rates --no-project --project Old": "--no-project goes alone",
		"move rates --root --folder Old":        "use --folder or --root, not both",
		"move clients --folder Reports":         `the table "clients" is in no project: add --project`,
		"move rates --folder Attic":             `no folder "Attic" in the project Billing`,
		"move rates --project Nope":             `no project named "Nope"`,
		"move nope --root":                      "no such table",
	})
	for _, got := range srv.took() {
		if !strings.HasPrefix(got, "GET ") {
			t.Errorf("it did %s anyway", got)
		}
	}
	checkBroken(t, answers, "table", map[string]string{"": "GET ws/tables", "list": "GET ws/projects", "ls": "GET ws/projects/p1", "show rates": "GET ws/projects", "create x": "POST ws/tables", "edit rates --drop day": rates, "move rates --root": rates, "delete rates --yes": "DELETE ws/tables/rates"})
}

func TestTableUses(t *testing.T) {
	const at = "GET ws/tables/rates/uses"
	answers := map[string]string{at: `{"workflows":[{"id":"w1","name":"Daily report","steps":["Keep it","Read it"]}],"apps":[{"id":"a1","name":"Quotes"}]}` + "\n" + `{"workflows":[],"apps":[]}`}
	srv := play(t, answers)
	if out, _, err := run(t, "table", "uses", "rates"); err != nil || flat(out) != "KIND NAME STEPS workflow Daily report Keep it, Read it app Quotes -" {
		t.Errorf("%v\n%s", err, out)
	}
	srv.took()
	if out, _, err := run(t, "table", "uses", "rates", "--column", "usd"); err != nil || out != "No workflow or app names it.\n" || srv.took()[0] != at+"?column=usd" {
		t.Errorf("of a column: %v %q", err, out)
	}
	if out, _, err := run(t, "table", "uses", "rates", "-o", "json"); err != nil || !strings.Contains(out, `"apps": []`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	checkBroken(t, answers, "table", map[string]string{"uses rates": at})
}

func TestTableImportAndExport(t *testing.T) {
	t.Setenv("TZ", "America/Sao_Paulo")
	const in, out = "POST ws/tables/rates/import", "GET ws/tables/rates/export.csv"
	answers := map[string]string{"GET ws/projects": twoProjects, "GET ws/projects/p1": inBilling, out: "day,usd", in: `{"imported":2,"columns":[{"name":"day","type":"date"},{"name":"usd","type":"number"}]}` + "\n" + `{"imported":1}`}
	srv := play(t, answers)
	dir := inFolder(t, map[string]string{"rates.csv": "day,usd\n2026-12-01,5.4\n2026-12-02,5.5\n"})
	file := filepath.Join(dir, "rates.csv")
	said, _, err := run(t, "table", "import", "rates", file, "--create", "--project", "Billing", "--folder", "Reports", "--column", "day:date", "--column", "usd:number")
	if err != nil || said != "Imported 2 rows into \"rates\".\nNew columns: day (date), usd (number)\n" {
		t.Errorf("import: %v %q", err, said)
	}
	if got := srv.took(); got[len(got)-1] != in+"?create=1&folderId=f1&projectId=p1&type=day%3Adate&type=usd%3Anumber&tz=America%2FSao_Paulo" {
		t.Errorf("it asked %v", got)
	}
	typeIn(t, "day,usd\n2026-12-03,5.6\n")
	if said, _, err := run(t, "table", "import", "rates", "-"); err != nil || said != "Imported 1 row into \"rates\".\n" {
		t.Errorf("import from standard input: %v %q", err, said)
	}
	srv.mu.Lock()
	if last := srv.asked[len(srv.asked)-1]; last.what != in+"?tz=America%2FSao_Paulo" || last.body != "day,usd\n2026-12-03,5.6\n" {
		t.Errorf("it sent %+v", last)
	}
	srv.asked = nil
	srv.mu.Unlock()

	if said, _, err := run(t, "table", "export", "rates"); err != nil || said != "day,usd" || srv.took()[0] != out {
		t.Errorf("export: %v %q", err, said)
	}
	to := filepath.Join(dir, "out.csv")
	if said, errOut, err := run(t, "table", "export", "rates", "--separator", "semicolon", "--bom", "--tz", "America/Sao_Paulo", "-o", to); err != nil || said != "" || !strings.HasSuffix(errOut, "Wrote "+to+"\n") || srv.took()[0] != out+"?bom=1&separator=semicolon&tz=America%2FSao_Paulo" {
		t.Errorf("export to a file: %v %q %q", err, said, errOut)
	}
	if b, err := os.ReadFile(to); err != nil || string(b) != "day,usd" {
		t.Errorf("the file has %q, %v", b, err)
	}
	checkRefusals(t, "table", map[string]string{"import rates nowhere.csv": "nowhere.csv: no such file", "import rates - --column day": `--column takes NAME:TYPE, not "day"`, "import rates - --folder Reports": "a folder needs its project", "export rates -o " + filepath.Join(dir, "no", "x.csv"): "no such file"})
	checkBroken(t, answers, "table", map[string]string{"import rates " + file: in, "export rates": out})
	play(t, map[string]string{in: "not json"})
	checkRefusals(t, "table", map[string]string{"import rates " + file: "unexpected answer from the server"})
}

func TestRows(t *testing.T) {
	const rows = "ws/tables/rates/rows"
	answers := map[string]string{"GET ws/tables/rates": ratesTable, "GET " + rows: `{"total":40,"rows":[{"id":12,"day":"2026-12-01","usd":5.4},{"id":13,"usd":1200000,"day":null}]}`,
		"POST " + rows: `[{"id":14},{"id":15}]`, "PATCH " + rows + "/12": "{}", "DELETE " + rows + "/12": "204 ", "DELETE " + rows + "/13": "204 ", "DELETE " + rows + "/99": refusing(404, "no such row")}
	srv := play(t, answers)
	out, errOut, err := run(t, "table", "row", "list", "rates", "--limit", "2", "--offset", "4", "--sort", "-id", "--search", "ana", "--where", `[{"column":"usd","op":"gt","value":5}]`)
	if err != nil || flat(out) != "ID DAY USD 12 2026-12-01 5.4 13 - 1200000" || errOut != "2 of 40 rows (see --limit and --offset)\n" {
		t.Errorf("list: %v\n%s\n%s", err, out, errOut)
	}
	if got := srv.took(); got[0] != "GET "+rows+"?limit=2&offset=4&search=ana&sort=-id&where=%5B%7B%22column%22%3A%22usd%22%2C%22op%22%3A%22gt%22%2C%22value%22%3A5%7D%5D" {
		t.Errorf("it asked %v", got)
	}
	if out, _, err := run(t, "tables", "rows", "ls", "rates", "-o", "json"); err != nil || !strings.HasPrefix(out, "[\n  {\n    \"day\":") {
		t.Errorf("list for programs: %v\n%s", err, out)
	}
	file := inFolder(t, map[string]string{"rows.yaml": "- {day: 2026-12-03, usd: 5.6}\n- {day: 2026-12-04, usd: 5.7}\n"}) + "/rows.yaml"
	if out, _, err := run(t, "table", "row", "create", "rates", "-f", file); err != nil || out != "Created 2 rows in \"rates\": id 14, 15\n" {
		t.Errorf("create from a file: %v %q", err, out)
	}
	srv.mu.Lock()
	if last := srv.asked[len(srv.asked)-1]; !strings.HasPrefix(last.body, `[{"day":"2026-12-03`) || !strings.HasSuffix(last.body, `"usd":5.7}]`) {
		t.Errorf("it sent %s", last.body)
	}
	srv.mu.Unlock()
	checkChanges(t, srv, "table row", []change{
		{`create rates --set day=2026-12-03 --set usd=5.6`, "POST " + rows, map[string]any{"day": "2026-12-03", "usd": 5.6}, "Created 2 rows in \"rates\": id 14, 15\n"},
		{`create rates --data '{"usd": 1}'`, "POST " + rows, map[string]any{"usd": 1.0}, "Created 2 rows in \"rates\": id 14, 15\n"},
		{`edit rates 12 --set usd=null`, "PATCH " + rows + "/12", map[string]any{"usd": nil}, "Updated row 12 of \"rates\".\n"},
	})
	if out, _, err := run(t, "table", "row", "delete", "rates", "12", "13"); err != nil || out != "Deleted 2 rows from \"rates\".\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	checkRefusals(t, "table row", map[string]string{"delete rates 12 99": "row 99: no such row", "create rates": "say what it holds: --set COLUMN=VALUE, --data or -f FILE", "edit rates 12": "say what it holds", "create rates --set usd": `"usd": use KEY=VALUE`,
		"create rates --set usd=1 --data {}": "use --set or --data/--file, not both", "create rates --data {} -f x": "use --data or --file, not both", "create rates -f nowhere.yaml": "nowhere.yaml", "create rates --data {": "read the data"})
	checkBroken(t, answers, "table row", map[string]string{"list rates": "GET " + rows, "ls rates": "GET ws/tables/rates", "create rates --set usd=1": "POST " + rows, "edit rates 12 --set usd=1": "PATCH " + rows + "/12"})
}

// A value of a row is shown on one line.
func TestCells(t *testing.T) {
	for want, v := range map[string]any{"-": nil, "Rua A, 10 Centro": "Rua A, 10\n  Centro", "0.1": 0.1, "1234567890": 1234567890.0, "true": true, `{"a":[1]}`: map[string]any{"a": []any{1.0}}, `["x"]`: []any{"x"}} {
		if got := cell(v); got != want {
			t.Errorf("%v is shown %q, want %q", v, got, want)
		}
	}
}

// A value typed in a command is what JSON says it is, or else a text.
func TestKeyValues(t *testing.T) {
	got, err := keyValues([]string{"price=5.5", "ok=true", "name=USD", `code="007"`, "tags=[1,2]", "empty=", " spaced =x=y"}, false)
	want := map[string]any{"price": 5.5, "ok": true, "name": "USD", "code": "007", "tags": []any{1.0, 2.0}, "empty": "", "spaced": "x=y"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%#v, %v", got, err)
	}
	if raw, _ := keyValues([]string{"token=123"}, true); raw["token"] != "123" {
		t.Errorf("as they were typed: %#v", raw)
	}
	for _, pair := range []string{"novalue", "=x", " =x"} {
		if _, err := keyValues([]string{pair}, false); err == nil {
			t.Errorf("%q is accepted", pair)
		}
	}
	if v, err := readDoc("", ""); v != nil || err != nil {
		t.Errorf("nothing given is %v, %v", v, err)
	}
}
