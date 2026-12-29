package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/manifest"
	"github.com/capikit/capiflow/internal/nodes"
)

const (
	// reportFile is a workflow file.
	reportFile = "workflow: Report\nsteps:\n  - name: By hand\n    type: trigger.manual\n"
	ratesFile  = "table: rates\ncolumns:\n  - {name: day, type: date}\n  - {name: usd, type: number}\n"
	dailyFile  = "workflow: Daily rates\nsettings:\n  error_workflow: Alert\nsteps:\n  - name: By hand\n    type: trigger.manual\n"
	alertFile  = "workflow: Alert\nsteps:\n  - name: Failure\n    type: trigger.error\n"
	quotesFile = "app: Quotes\nslug: quotes\npages:\n  - title: All\n    blocks:\n      - {type: table, with: {table: rates}}\n"
	aContainer = "kind: container\nname: site\nimage: registry.example.com/site:1.0\n"
)

// shelf is a server that keeps the tables, workflows and apps that files
// describe, as far as the commands about files look at them.
type shelf struct {
	t      *testing.T
	tables map[string]tableInfo
	flows  map[string]string // name: what its draft is, as a file
	apps   map[string]domain.App
	asked  []string // what changes something, and the questions about a workflow
	wrong  []manifest.Problem
	refuse string // "METHOD PATH" that is refused
}

func newShelf(t *testing.T) *shelf {
	s := &shelf{t: t, tables: map[string]tableInfo{}, flows: map[string]string{}, apps: map[string]domain.App{}}
	covServer(t, s.handle)
	return s
}

func (s *shelf) took() []string {
	out := s.asked
	s.asked = nil
	return out
}

func (s *shelf) handle(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/workspaces/"+testWorkspace)
	what := r.Method + " " + path
	out := func(status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	no := func(status int, message string) {
		out(status, map[string]any{"error": map[string]any{"message": message}})
	}
	if r.Method != "GET" {
		s.asked = append(s.asked, strings.TrimSuffix(what+"?"+r.URL.RawQuery, "?"))
	}
	if s.refuse != "" && strings.HasPrefix(what, s.refuse) {
		no(500, "broken")
		return
	}
	_, last, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	switch {
	case what == "GET /projects":
		out(200, []project{{ID: "p1", Name: "Billing"}, {ID: "p2", Name: "Site & shop"}})
	case what == "GET /projects/p1":
		out(200, map[string]any{"project": map[string]any{"id": "p1", "name": "Billing"}, "folders": []domain.Folder{{ID: "f1", Name: "Daily"}}})
	case what == "GET /tables":
		list := []tableInfo{}
		for _, name := range []string{"clients", "rates"} {
			if t, ok := s.tables[name]; ok && (r.URL.Query().Get("project") == "" || r.URL.Query().Get("project") == t.ProjectID) {
				list = append(list, t)
			}
		}
		out(200, list)
	case strings.HasPrefix(what, "GET /tables/"):
		if t, ok := s.tables[last]; ok {
			out(200, t)
			return
		}
		no(404, "no such table")
	case what == "POST /tables":
		var t tableInfo
		_ = json.NewDecoder(r.Body).Decode(&t)
		s.tables[t.Name] = t
		out(201, t)
	case strings.HasPrefix(what, "PATCH /tables/"):
		var in struct {
			Add                 []manifest.TableColumn
			ProjectID, FolderID *string
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		t := s.tables[last]
		t.Columns = append(t.Columns, in.Add...)
		if in.ProjectID != nil {
			t.ProjectID, t.FolderID = *in.ProjectID, *in.FolderID
		}
		s.tables[last] = t
		out(200, t)
	case what == "GET /workflows":
		list := []map[string]any{}
		for _, name := range []string{"Alert", "Daily rates", "Report"} {
			if _, ok := s.flows[name]; ok {
				list = append(list, map[string]any{"id": "id-" + name[:1], "name": name})
			}
		}
		out(200, list)
	case strings.HasSuffix(path, "/export"):
		for name, text := range s.flows {
			if path == "/workflows/id-"+name[:1]+"/export" {
				_, _ = io.WriteString(w, text)
			}
		}
	case what == "POST /workflows/apply":
		text, _ := io.ReadAll(r.Body)
		m, _ := manifest.Parse(text)
		if len(s.wrong) > 0 {
			out(422, map[string]any{"problems": s.wrong})
			return
		}
		if of := m.Settings; of != nil && of.ErrorWorkflow != "" && s.flows[of.ErrorWorkflow] == "" {
			out(422, map[string]any{"problems": []manifest.Problem{{Message: fmt.Sprintf("settings.error_workflow: there is no workflow named %q", of.ErrorWorkflow)}}})
			return
		}
		was, there := s.flows[m.Workflow]
		differs := strings.TrimSpace(was) != strings.TrimSpace(string(text))
		is := map[string]any{"workflow": map[string]any{"name": m.Workflow}, "created": !there, "changed": differs}
		publish, dry := r.URL.Query().Get("publish") == "1", r.URL.Query().Get("dry_run") == "1"
		if publish && differs {
			is["publishes"] = true
			if !dry {
				is["published"] = map[string]any{"number": 4}
			}
		}
		if there && dry && differs {
			is["changes"], _ = manifest.Changes([]byte(was), text)
		}
		if !dry {
			s.flows[m.Workflow] = string(text)
		}
		out(200, is)
	case what == "GET /apps":
		list := []domain.App{}
		for _, a := range s.apps {
			list = append(list, a)
		}
		out(200, list)
	case strings.HasPrefix(what, "GET /apps/"):
		for slug, a := range s.apps {
			if slug == last || a.ID == last {
				out(200, a)
				return
			}
		}
		no(404, "no such app")
	case what == "POST /apps", strings.HasPrefix(what, "PUT /apps/"):
		var a domain.App
		_ = json.NewDecoder(r.Body).Decode(&a)
		a.ID = "a1"
		if a.Domain == "" { // left out, it is kept
			a.Domain = s.apps[a.Slug].Domain
		}
		s.apps[a.Slug] = a
		out(200, a)
	case what == "GET /workspaces", r.URL.Path == "/api/v1/workspaces":
		_, _ = io.WriteString(w, twoWorkspaces)
	default:
		s.t.Errorf("the server was asked %s", what)
		no(418, what)
	}
}

// All the files are read and checked together, then applied together, in the
// order that lets each find what it uses: tables, workflows (one after the one
// it names), apps.
func TestApplyFiles(t *testing.T) {
	dir := inFolder(t, map[string]string{"flows/a.yml": quotesFile + "---\n" + dailyFile, "flows/b.yaml": alertFile, "flows/notes.txt": "workflow: nothing", "flows/.hidden.yaml": "table: nothing",
		"flows/old/c.yaml": reportFile, "rates.yaml": ratesFile})
	flows, rates := filepath.Join(dir, "flows"), filepath.Join(dir, "rates.yaml")
	srv := newShelf(t)
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	// diff and --dry-run only ask, and answer the same.
	would := "table \"rates\" would be created\nworkflow \"Alert\" would be created\nworkflow \"Daily rates\" would be created\napp \"quotes\" would be created\n"
	for _, args := range [][]string{{"apply", "-f", flows, "-f", rates, "--dry-run"}, {"diff", "-f", rates, "-f", flows}, {"diff", flows, rates}} {
		out, errOut, err := run(t, args...)
		if err != nil || out != would || strings.Contains(errOut, "→") || strings.Contains(errOut, "--publish") {
			t.Errorf("%v: %q %q %v", args, out, errOut, err)
		}
		if got := srv.took(); !slices.Equal(got, []string{"POST /workflows/apply?dry_run=1&tables=rates", "POST /workflows/apply?dry_run=1&tables=rates"}) {
			t.Errorf("%v asked %v", args, got)
		}
	}

	out, errOut, err := run(t, "apply", "-f", flows, "-f", rates, filepath.Join(flows, "b.yaml")) // as the shell writes flows*.yaml
	want := "table \"rates\" created\nworkflow \"Alert\" created\nworkflow \"Daily rates\" created\napp \"quotes\" created, at " + s.Server + "/apps/a1\n"
	if err != nil || out != want {
		t.Errorf("wrote %q, %v", out, err)
	}
	if !strings.Contains(errOut, "Note: "+flows+": folders inside it are not read, name them too: -f "+filepath.Join(flows, "old")+"\n") || !strings.Contains(errOut, "\nNote: a workflow runs as it was last published: add --publish") {
		t.Errorf("said %q", errOut)
	}
	if got := srv.took(); len(got) < 2 || !slices.Equal(got[2:], []string{"POST /tables", "POST /workflows/apply?tables=rates", "POST /workflows/apply?tables=rates", "POST /apps"}) {
		t.Errorf("asked %v", got)
	}

	// Applied again, nothing changes.
	out, errOut, err = run(t, "apply", "-f", flows, "-f", rates)
	if err != nil || out != strings.NewReplacer("created", "unchanged").Replace(want) || strings.Contains(errOut, "--publish") {
		t.Errorf("the second time: %q %q %v", out, errOut, err)
	}
	if got := strings.Join(srv.took(), "\n"); strings.Contains(got, "tables\n") || strings.Contains(got, "/apps") {
		t.Errorf("the second time it asked %v", got)
	}

	// What differs is under each, and --publish says as which version.
	files := map[string]string{"rates.yaml": ratesFile + "  - {name: eur, type: number}\n", "daily.yaml": strings.Replace(dailyFile, "By hand", "On demand", 1), "quotes.yaml": strings.Replace(quotesFile, "app: Quotes", "app: Prices", 1)}
	changed := inFolder(t, files)
	out, errOut, err = run(t, "diff", "-f", changed)
	want = `table "rates" would be updated
  + columns.eur: "number"
workflow "Daily rates" would be updated
  - steps.By hand: {"name":"By hand","type":"trigger.manual"}
  + steps.On demand: {"name":"On demand","type":"trigger.manual"}
app "quotes" would be updated, at ` + s.Server + `/apps/a1
  ~ app: "Quotes" -> "Prices"
`
	if err != nil || out != want || errOut != "" {
		t.Errorf("what differs: %v %q\n%s\nwant\n%s", err, errOut, out, want)
	}
	out, errOut, err = run(t, "apply", "-f", changed, "--publish")
	if err != nil || out != strings.NewReplacer("would be updated\n  -", "updated, published as version 4\n  -", "would be updated", "updated").Replace(want) || strings.Contains(errOut, "--publish") {
		t.Errorf("published: %v %q\n%s", err, errOut, out)
	}
	if got := srv.took(); len(got) < 3 || !slices.Equal(got[len(got)-3:], []string{"PATCH /tables/rates", "POST /workflows/apply?publish=1&tables=rates", "PUT /apps/a1"}) {
		t.Errorf("asked %v", got)
	}

	// For programs, everything of each.
	out, errOut, err = run(t, "apply", "-f", dir+"/rates.yaml", "-f", filepath.Join(changed, "daily.yaml"), "-o", "json")
	var got []Applied
	if err != nil || json.Unmarshal([]byte(out), &got) != nil || len(got) != 2 || got[0].File != rates || got[0].Kind != "table" || got[0].Name != "rates" || got[0].Action != unchanged || strings.Contains(errOut, "→") {
		t.Errorf("as json: %q %q %v", out, errOut, err)
	}
	if out, _, err := run(t, "diff", "-f", rates, "-o", "yaml"); err != nil || !strings.Contains(out, "action: unchanged\n") {
		t.Errorf("as yaml: %q %v", out, err)
	}

	typeIn(t, reportFile)
	if out, _, err := run(t, "apply", "-f", "-"); err != nil || out != "workflow \"Report\" created\n" {
		t.Errorf("standard input: %q %v", out, err)
	}
	// Nobody signed in.
	scratch(t)
	t.Setenv("CAPIFLOW_SERVER", "")
	t.Setenv("CAPIFLOW_TOKEN", "")
	for _, args := range [][]string{{"apply", "-f", flows}, {"diff", "-f", flows}, {"export"}} {
		if _, _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), "not logged in") {
			t.Errorf("%v without a login: %v", args, err)
		}
	}
}

// A table file says where the table is and which columns it has; nothing is
// taken out, and what stays as it was is said.
func TestApplyATable(t *testing.T) {
	srv := newShelf(t)
	srv.tables["rates"] = tableInfo{Name: "rates", ProjectID: "p2", Columns: []manifest.TableColumn{{Name: "day", Type: "date"}, {Name: "usd", Type: "number"}, {Name: "old", Type: "text"}}}
	file := inFolder(t, map[string]string{"rates.yaml": "table: rates\nproject: Billing\nfolder: Daily\ncolumns: [{name: day, type: text}, {name: eur, type: number}]\n"}) + "/rates.yaml"
	out, errOut, err := run(t, "diff", "-f", file)
	if err != nil || out != "table \"rates\" would be updated\n  + columns.eur: \"number\"\n  ~ project: \"Site & shop\" -> \"Billing\"\n  + folder: \"Daily\"\n" ||
		errOut != file+": warning: the column day stays date: applying a file does not change the type of a column\n" {
		t.Errorf("%v\n%s\n%s", err, out, errOut)
	}
	if _, _, err := run(t, "apply", "-f", file, "--strict"); err == nil || !strings.HasPrefix(err.Error(), file+" (table/rates): the column day stays date") || len(srv.took()) > 0 {
		t.Errorf("--strict: %v", err)
	}
	if out, _, err := run(t, "apply", "-f", file); err != nil || !strings.HasPrefix(out, "table \"rates\" updated\n") {
		t.Errorf("applied: %v %q", err, out)
	}
	if is := srv.tables["rates"]; is.ProjectID != "p1" || is.FolderID != "f1" || len(is.Columns) != 4 {
		t.Errorf("it is %+v", is)
	}
	if out, _, err := run(t, "diff", "-f", file); err != nil || !strings.HasPrefix(out, "table \"rates\" unchanged\n") {
		t.Errorf("again: %v %q", err, out)
	}
	for text, want := range map[string]string{
		"table: rates\ncolumns: [{name: id, type: number}]\n":                              "id",
		"table: news\ncolumns: [{name: title, type: words}]\n":                             "words",
		"table: news\nfolder: Daily\ncolumns: [{name: title, type: text}]\n":               "folder",
		"table: news\nproject: Garden\ncolumns: [{name: title, type: text}]\n":             `no project named "Garden"`,
		"table: news\nproject: Billing\nfolder: Attic\ncolumns: [{name: a, type: text}]\n": `no folder "Attic"`,
		"table: news\ncolumns: [{name: a, type: text}, {name: a, type: text}]\n":           "a",
		"table: news\nowner: Ana\ncolumns: [{name: a, type: text}]\n":                      "owner",
	} {
		file := inFolder(t, map[string]string{"t.yaml": text}) + "/t.yaml"
		if _, _, err := run(t, "diff", "-f", file); err == nil || !strings.HasPrefix(err.Error(), file) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %s", text, err, want)
		}
	}
	for _, what := range []string{"GET /tables/rates", "GET /projects"} {
		srv.tables["rates"] = tableInfo{Name: "rates", ProjectID: "p2"}
		srv.refuse = what
		if _, _, err := run(t, "diff", "-f", file); err == nil || !strings.Contains(err.Error(), "broken") {
			t.Errorf("%s fails: %v", what, err)
		}
	}
}

// An app becomes what its file says. What a visitor would miss is told, and
// refused when the file is applied strictly.
func TestApplyAnApp(t *testing.T) {
	srv := newShelf(t)
	srv.apps["quotes"] = domain.App{ID: "a1", Slug: "quotes", Name: "Quotes", ProjectID: "p2", Access: "internal", Pages: []domain.AppPage{{Title: "All", Sections: []domain.AppSection{{Blocks: []domain.AppBlock{{Type: "table", W: 12, H: 2, Props: map[string]any{"table": "rates"}}}}}}}}
	dir := inFolder(t, map[string]string{"a.yaml": "app: Quotes\nslug: quotes\nproject: Billing\npages:\n  - title: All\n    blocks: [{type: table, with: {table: rates, colour: red}}]\n"})
	file := filepath.Join(dir, "a.yaml")
	out, errOut, err := run(t, "diff", "-f", file)
	if err != nil || !strings.Contains(out, "app \"quotes\" would be updated, at ") || !strings.Contains(out, "\n  ~ project: \"Site & shop\" -> \"Billing\"\n") ||
		!strings.Contains(errOut, `a.yaml: warning: page "All": a table has no "colour"`) || !strings.Contains(errOut, `there is no table "rates" in this workspace; the table shows nothing until there is one`) {
		t.Errorf("%v\n%s\n%s", err, out, errOut)
	}
	if _, _, err := run(t, "diff", "-f", file, "--strict"); err == nil || strings.Count(err.Error(), file+" (app/quotes): page \"All\": ") != 2 {
		t.Errorf("--strict: %v", err)
	}
	srv.tables["rates"] = tableInfo{Name: "rates"}
	if _, errOut, err := run(t, "apply", "-f", file); err != nil || strings.Contains(errOut, "there is no table") {
		t.Errorf("with its table: %v\n%s", err, errOut)
	}
	if a := srv.apps["quotes"]; a.ProjectID != "p1" {
		t.Errorf("it is %+v", a)
	}

	// Its address: a file that does not say it keeps the one there is.
	at := inFolder(t, map[string]string{"at.yaml": strings.Replace(quotesFile, "slug: quotes\n", "slug: quotes\ndomain: https://Shop.example.com/\n", 1), "same.yaml": strings.Replace(quotesFile, "title: All", "title: Each", 1), "bad.yaml": strings.Replace(quotesFile, "slug: quotes\n", "slug: quotes\ndomain: 192.0.2.10\n", 1)})
	if out, errOut, err := run(t, "diff", "-f", at+"/at.yaml"); err != nil || !strings.Contains(out, "\n  + domain: \"shop.example.com\"\n") || strings.Contains(errOut, "note:") {
		t.Errorf("an address, asked: %v\n%s\n%s", err, out, errOut)
	}
	if out, errOut, err := run(t, "apply", "-f", at+"/at.yaml"); err != nil || !strings.HasPrefix(out, "app \"quotes\" updated, at shop.example.com\n") || !strings.Contains(errOut, "/at.yaml: note: capiflow app address quotes says whether it opens at shop.example.com\n") {
		t.Errorf("an address: %v\n%s\n%s", err, out, errOut)
	}
	if out, errOut, err := run(t, "apply", "-f", at+"/same.yaml"); err != nil || strings.Contains(out, "domain") || srv.apps["quotes"].Domain != "shop.example.com" || strings.Contains(errOut, "note:") {
		t.Errorf("without its address: %v\n%s\n%s", err, out, errOut)
	}
	if _, _, err := run(t, "diff", "-f", at+"/bad.yaml"); err == nil || !strings.Contains(err.Error(), "a name, like shop.example.com, and not the number of a machine") {
		t.Errorf("a wrong address: %v", err)
	}
	garden := inFolder(t, map[string]string{"g.yaml": "app: X\nproject: Garden\npages: [{title: All, blocks: [{type: divider}]}]\n", "bad.yaml": "app: X\ncolour: red\n"})
	if _, _, err := run(t, "diff", "-f", garden+"/g.yaml"); err == nil || !strings.Contains(err.Error(), `(app/x): no project named "Garden"`) {
		t.Errorf("a project that is not there: %v", err)
	}
	if _, _, err := run(t, "diff", "-f", garden+"/bad.yaml"); err == nil || !strings.Contains(err.Error(), "colour") {
		t.Errorf("a wrong field: %v", err)
	}
	for _, what := range []string{"GET /apps/", "GET /workflows", "GET /projects", "GET /tables", "PUT /apps"} {
		srv.refuse, srv.apps["quotes"] = what, domain.App{ID: "a1", Slug: "quotes", ProjectID: "p2"}
		if _, _, err := run(t, "apply", "-f", file); err == nil || !strings.Contains(err.Error(), "broken") {
			t.Errorf("%s fails: %v", what, err)
		}
	}
	srv.refuse = "POST /apps"
	delete(srv.apps, "quotes")
	if _, _, err := run(t, "apply", "-f", file); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Errorf("not created: %v", err)
	}
}

// An app saved before the workflow it runs existed names it; now that it is
// there, the app is saved again.
func TestApplyAnAppWhoseWorkflowCameLater(t *testing.T) {
	srv := newShelf(t)
	srv.flows["Report"] = reportFile
	button := func(ref string) domain.App {
		return domain.App{ID: "a1", Slug: "ops", Name: "Ops", Access: "internal", Pages: []domain.AppPage{{Title: "All", Sections: []domain.AppSection{{Blocks: []domain.AppBlock{{ID: "b1", Type: "button", W: 12, H: 2, Props: map[string]any{"label": "Go", "workflow": ref}}}}}}}}
	}
	file := inFolder(t, map[string]string{"ops.yaml": "app: Ops\npages:\n  - title: All\n    blocks: [{type: button, with: {label: Go, workflow: Report}}]\n"}) + "/ops.yaml"
	srv.apps["ops"] = button("Report")
	if out, _, err := run(t, "diff", "-f", file); err != nil || !strings.HasPrefix(out, "app \"ops\" would be updated") || !strings.Contains(out, "\n  + workflow: \"Report\"\n") {
		t.Errorf("by its name: %v\n%s", err, out)
	}
	srv.apps["ops"] = button("id-R")
	if out, _, err := run(t, "diff", "-f", file); err != nil || !strings.HasPrefix(out, "app \"ops\" unchanged") {
		t.Errorf("by its id: %v\n%s", err, out)
	}
}

// What can be seen to be wrong is said at once, all of it, and nothing is
// asked of the server.
func TestFilesThatCannotBeRead(t *testing.T) {
	srv := newShelf(t)
	dir := inFolder(t, map[string]string{"rates.yaml": ratesFile, "two.yaml": alertFile + "---\n" + ratesFile, "broken.yaml": "table: [\n", "nokind.yaml": ratesFile + "---\nname: x\n",
		"empty.yaml": "", "none/readme.md": "x", "deep/in/a.yaml": ratesFile, "box.yaml": aContainer, "job.yaml": ratesFile + "---\nkind: Image\nname: x\n",
		"step.yaml": "workflow: X\nsteps:\n  - {name: A, typo: x}\n  - {name: A}\n"})
	at := func(names ...string) []string {
		args := []string{"apply"}
		for _, n := range names {
			args = append(args, "-f", filepath.Join(dir, n))
		}
		return args
	}
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"apply"}, []string{"name a file or a folder with -f (-f - for standard input)"}},
		{[]string{"diff"}, []string{"name a file or a folder with -f (-f - for standard input)"}},
		{at("missing.yaml"), []string{"missing.yaml: no such file"}},
		{at("none"), []string{"no .yaml or .yml file in " + filepath.Join(dir, "none")}},
		{at("deep"), []string{"no .yaml or .yml file in " + filepath.Join(dir, "deep") + "; folders inside it are not read, name them too: -f " + filepath.Join(dir, "deep", "in")}},
		{at("rates.yaml", "two.yaml"), []string{filepath.Join(dir, "two.yaml") + ", document 2 (table/rates): " + filepath.Join(dir, "rates.yaml") + " describes it too; keep one of them"}},
		{at("empty.yaml"), []string{"the files are empty"}},
		// What a capibox takes is named, with the command that takes it.
		{at("box.yaml"), []string{filepath.Join(dir, "box.yaml") + ": this is a container of capibox: capibox apply -f " + filepath.Join(dir, "box.yaml")}},
		{at("job.yaml"), []string{filepath.Join(dir, "job.yaml") + ", document 2: this is an image of capibox: capibox apply -f "}},
		// Each file's own trouble, together. "document 1" is only said of a
		// file with more than one.
		{at("broken.yaml", "nokind.yaml", "step.yaml"), []string{filepath.Join(dir, "broken.yaml") + ": ", filepath.Join(dir, "nokind.yaml") + ", document 2: ", filepath.Join(dir, "step.yaml") + ": line 3: "}},
		{at("broken.yaml", "missing.yaml", "gone.yaml"), []string{"missing.yaml: no such file", "gone.yaml: no such file"}},
	} {
		_, _, err := run(t, c.args...)
		for _, want := range c.want {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("capiflow %v: %v\nwant: %s", c.args, err, want)
			}
		}
	}
	typeIn(t, aContainer)
	if _, _, err := run(t, "apply", "-f", "-"); err == nil || err.Error() != "standard input: this is a container of capibox: capibox apply -f -" {
		t.Errorf("standard input: %v", err)
	}
	if got := srv.took(); len(got) != 0 {
		t.Errorf("the server was asked %v", got)
	}
	if _, err := openFiles([]string{filepath.Join(dir, "missing.yaml")}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that is not there: %v", err)
	}
	if os.Getuid() != 0 {
		closed := filepath.Join(dir, "none")
		if err := os.Chmod(closed, 0); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(closed, 0o755)
		if _, err := openFiles([]string{closed}); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("a folder that may not be read: %v", err)
		}
	}
	many := strings.Repeat("table: a\n---\n", MaxDocuments+1)
	if _, err := readDocuments([]nodes.File{{Name: "many.yaml", Data: []byte(many)}}); err == nil || !strings.Contains(err.Error(), "many.yaml: the files describe more than 500 things") {
		t.Errorf("too many: %v", err)
	}
	// Each project may have a workflow of the same name.
	same := "workflow: Report\nproject: A\nsteps: [{name: By hand, type: trigger.manual}]\n---\nworkflow: report\nproject: B\nsteps: [{name: By hand, type: trigger.manual}]\n"
	if s, err := readDocuments([]nodes.File{{Name: "two.yaml", Data: []byte(same)}}); err != nil || len(s.docs) != 2 {
		t.Errorf("one name in two projects: %v", err)
	}
}

// What the server finds wrong is said with the file, and with which one in it.
// Nothing is changed then.
func TestRefusedFileIsNamed(t *testing.T) {
	srv := newShelf(t)
	dir := inFolder(t, map[string]string{"two.yaml": ratesFile + "---\n" + reportFile, "app.yaml": quotesFile, "daily.yaml": dailyFile})
	two, daily := filepath.Join(dir, "two.yaml"), filepath.Join(dir, "daily.yaml")
	srv.wrong = []manifest.Problem{{Line: 3, Step: "By hand", Message: "unknown type trigger.manuel"}, {Line: 4, Message: "a typo", Warning: true}, {Line: 5, Message: "no next step"}}
	out, _, err := run(t, "apply", "-f", two)
	place := two + ", document 2 (workflow/Report): "
	if err == nil || err.Error() != place+srv.wrong[0].String()+"\n"+place+srv.wrong[2].String() || out != "" {
		t.Errorf("%q %v", out, err)
	}
	if _, there := srv.tables["rates"]; there {
		t.Error("something was changed")
	}
	srv.wrong = nil

	// The workflow that another calls when it fails has to be there, or to come
	// in the same files.
	if _, _, err := run(t, "apply", "-f", daily); err == nil || !strings.Contains(err.Error(), daily+" (workflow/Daily rates): ") || !strings.Contains(err.Error(), `there is no workflow named "Alert"`) {
		t.Errorf("without its error workflow: %v", err)
	}
	// Refused halfway: what was done before is listed.
	srv.refuse = "POST /apps"
	out, _, err = run(t, "apply", "-f", two, "-f", filepath.Join(dir, "app.yaml"))
	if out != "table \"rates\" created\nworkflow \"Report\" created\n" || err == nil || err.Error() != filepath.Join(dir, "app.yaml")+" (app/quotes): broken\nwhat is listed above was done before it" {
		t.Errorf("half done: %q %v", out, err)
	}
	srv.refuse = "POST /workflows/apply"
	if _, _, err := run(t, "diff", "-f", two); err == nil || err.Error() != place+"broken" {
		t.Errorf("refused as a whole: %v", err)
	}
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 500 {
		t.Errorf("the server's own error is lost: %#v", err)
	}
	srv.refuse = "GET /workflows"
	if _, _, err := run(t, "diff", "-f", daily, "-f", inFolder(t, map[string]string{"alert.yaml": alertFile})); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Errorf("a list that cannot be read: %v", err)
	}
}

// What a workflow of a repository applies: all of it, published.
func TestApplyFilesOfARepository(t *testing.T) {
	srv := newShelf(t)
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewClient(s)
	if err != nil {
		t.Fatal(err)
	}
	files := []nodes.File{{Name: "daily.yaml", Data: []byte(dailyFile)}, {Name: "alert.yaml", Data: []byte(alertFile)}, {Name: "rates.yaml", Data: []byte(ratesFile)}}
	list, err := ApplyFiles(t.Context(), c, files, true)
	if err != nil || len(list) != 3 || list[0].Name != "rates" || list[0].Action != created || len(srv.flows) > 0 {
		t.Fatalf("asked only: %v %+v", err, list)
	}
	list, err = ApplyFiles(t.Context(), c, files, false)
	if err != nil || len(list) != 3 || list[2].File != "daily.yaml" || list[2].Kind != "workflow" || list[2].Version != 4 || !list[2].Changed() {
		t.Fatalf("applied: %v %+v", err, list)
	}
	files[0].Data = []byte(strings.Replace(dailyFile, "By hand", "On demand", 1))
	list, err = ApplyFiles(t.Context(), c, files, false)
	if err != nil || len(list) != 3 || list[0].Changed() || len(list[2].Changes) != 2 {
		t.Fatalf("one changed: %v %+v", err, list)
	}
	srv.refuse = "POST /tables"
	delete(srv.tables, "rates")
	if list, err := ApplyFiles(t.Context(), c, files, false); err == nil || len(list) != 0 || err.Error() != "rates.yaml (table/rates): broken" {
		t.Errorf("refused: %v %+v", err, list)
	}
	srv.refuse = "POST /workflows"
	if _, err := ApplyFiles(t.Context(), c, files, false); err == nil {
		t.Error("refused when asked, and applied")
	}
	if _, err := ApplyFiles(t.Context(), c, nil, false); err == nil || !strings.Contains(err.Error(), "the files are empty") {
		t.Errorf("no files: %v", err)
	}
	if _, err := ApplyFiles(t.Context(), c, []nodes.File{{Name: "box.yaml", Data: []byte(aContainer)}}, false); err == nil || !strings.Contains(err.Error(), "box.yaml: this is a container of capibox") {
		t.Errorf("a container: %v", err)
	}
}

// inside answers requests that never leave the process, each with its status.
type inside func(r *http.Request) (int, string)

func (f inside) RoundTrip(r *http.Request) (*http.Response, error) {
	status, text := f(r)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(text)), Request: r}, nil
}

// The server applies files to itself, with no login and no address: an app
// opens at its path.
func TestApplyInTheServer(t *testing.T) {
	scratch(t)
	var asked []string
	c := NewInProcess(testWorkspace, inside(func(r *http.Request) (int, string) {
		what := r.Method + strings.TrimPrefix(r.URL.Path, "/api/v1/workspaces/"+testWorkspace)
		asked = append(asked, what)
		switch what {
		case "GET/tables":
			return http.StatusOK, "[]"
		case "POST/apps":
			return http.StatusCreated, `{"id":"a1","slug":"quotes"}`
		}
		return http.StatusNotFound, "{}"
	}))
	a, err := Apply(t.Context(), c, []byte(quotesFile), true, false)
	if err != nil || a.Message != `app "quotes" created, at /apps/a1` || !slices.Equal(asked, []string{"GET/tables", "GET/apps/quotes", "POST/apps"}) {
		t.Errorf("%+v %v, asked %v", a, err, asked)
	}
	// All that is wrong with a document, in a line.
	if got := (mistakes{"no name", "no steps"}).Error(); got != "no name; no steps" {
		t.Errorf("mistakes: %q", got)
	}
}

// One document, as the server's manifests folder applies it: a sentence says
// what happened.
func TestApplyOne(t *testing.T) {
	srv := newShelf(t)
	s, _ := Load()
	c, err := NewClient(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		text, want string
		dry        bool
	}{
		{reportFile, `workflow "Report" would be created and published`, true}, {reportFile, `workflow "Report" created, published as version 4`, false},
		{reportFile, `workflow "Report" unchanged`, false}, {ratesFile, `table "rates" created`, false}, {ratesFile, `table "rates" unchanged`, true},
	} {
		if a, err := Apply(t.Context(), c, []byte(step.text), true, step.dry); err != nil || a.Message != step.want {
			t.Errorf("%q %v, want %q", a.Message, err, step.want)
		}
	}
	if _, err := Apply(t.Context(), c, []byte(aContainer), true, false); err == nil || err.Error() != "this is a container of capibox: capibox apply -f FILE" {
		t.Errorf("a container: %v", err)
	}
	if _, err := Apply(t.Context(), c, []byte("name: x\n"), true, false); err == nil {
		t.Error("a file that describes nothing")
	}

	// The draft is as the file says, and what runs is not; a warning; and a
	// change that the server does not show.
	for answer, want := range map[string]Applied{
		`{"workflow":{"name":"Report"},"publishes":true}`:                                          {Action: updated, Message: `workflow "Report" unchanged, and would be published`},
		`{"workflow":{"name":"Report"},"changed":true}`:                                            {Action: updated, Message: `workflow "Report" would be updated`, Notes: []string{"note: what differs is not shown: a secret, or something the file does not say"}},
		`{"workflow":{"name":"Report"},"problems":[{"line":3,"message":"a typo","warning":true}]}`: {Action: unchanged, Message: `workflow "Report" unchanged`, Notes: []string{"warning: line 3: a typo"}},
	} {
		covServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, answer) })
		s, _ := Load()
		c, err := NewClient(s)
		if err != nil {
			t.Fatal(err)
		}
		a, err := Apply(t.Context(), c, []byte(reportFile), true, true)
		if err != nil || a.Action != want.Action || a.Message != want.Message || !slices.Equal(a.Notes, want.Notes) {
			t.Errorf("%s: %+v %v", answer, a, err)
		}
	}
	_ = srv
}

// export writes the file that apply takes back: of everything, of a kind or of
// one thing.
func TestExport(t *testing.T) {
	srv := newShelf(t)
	srv.tables["clients"] = tableInfo{Name: "clients", Columns: []manifest.TableColumn{{Name: "name", Type: "text"}}}
	srv.tables["rates"] = tableInfo{Name: "rates", ProjectID: "p1", FolderID: "f1", Columns: []manifest.TableColumn{{Name: "usd", Type: "number"}}}
	srv.flows["Report"], srv.flows["Alert"] = strings.Replace(reportFile, "trigger.manual\n", "http.request\n    with:\n      headers: {X-Api-Key: 0123456789abcdef}\n", 1), alertFile
	srv.apps["quotes"] = domain.App{ID: "a1", Slug: "quotes", Name: "Quotes", ProjectID: "p2", Access: "internal", Pages: []domain.AppPage{{Title: "All", Sections: []domain.AppSection{{Blocks: []domain.AppBlock{{Type: "button", W: 12, H: 2, Props: map[string]any{"label": "Go", "workflow": "id-R"}}}}}}}}

	all, errOut, err := run(t, "export")
	if err != nil || strings.Count(all, "\n---\n") != 4 || !strings.HasPrefix(all, "table: clients\n") || !strings.Contains(all, "\ntable: rates\nproject: Billing\nfolder: Daily\n") ||
		!strings.Contains(all, "\napp: Quotes\nproject: Site & shop\n") || !strings.Contains(all, "workflow: Report\n") {
		t.Fatalf("everything: %v\n%s", err, all)
	}
	if !strings.Contains(errOut, `Note: workflow "Report", `) || !strings.Contains(errOut, "looks like a key, and is in the file as it was typed; a connection keeps it on the server\n") {
		t.Errorf("a typed key: %q", errOut)
	}
	// It is what apply takes back, and finds nothing to change.
	file := filepath.Join(t.TempDir(), "all.yaml")
	if out, errOut, err := run(t, "export", "-o", file); err != nil || out != "" || !strings.HasSuffix(errOut, "Wrote "+file+"\n") {
		t.Errorf("to a file: %q %q %v", out, errOut, err)
	}
	if out, errOut, err := run(t, "diff", "-f", file); err != nil || strings.Count(out, "unchanged") != 5 {
		t.Errorf("given back: %v\n%s\n%s", err, out, errOut)
	}
	for _, c := range []struct {
		args []string
		has  []string
	}{
		{[]string{"export", "tables"}, []string{"table: clients\n", "table: rates\n"}},
		{[]string{"export", "table", "rates"}, []string{"table: rates\n"}},
		{[]string{"export", "table", "--project", "Billing"}, []string{"table: rates\n"}},
		{[]string{"export", "workflow", "report"}, []string{"workflow: Report\n"}},
		{[]string{"workflow", "export", "Alert"}, []string{"workflow: Alert\n"}},
		{[]string{"workflow", "export"}, []string{"workflow: Alert\n", "workflow: Report\n"}},
		{[]string{"app", "export", "quotes"}, []string{"slug: quotes\n"}},
		{[]string{"export", "App"}, []string{"slug: quotes\n"}},
	} {
		out, _, err := run(t, c.args...)
		ok := err == nil && strings.Count(out, "---\n") == len(c.has)-1
		for _, part := range c.has {
			ok = ok && strings.Contains(out, part)
		}
		if !ok {
			t.Errorf("%v: %v\n%s", c.args, err, out)
		}
	}
	for want, args := range map[string][]string{
		`there is no kind "Report" (there are: table, workflow, app); a workflow of that name: capiflow export workflow Report`: {"export", "Report"},
		"too many words":            {"export", "table", "a", "b"},
		`no workflow named "Nope"`:  {"export", "workflow", "Nope"},
		"no such table":             {"export", "table", "nope"},
		`no app named "nope"`:       {"export", "app", "nope"},
		`no project named "Garden"`: {"export", "--project", "Garden"},
		"not a directory":           {"export", "-o", filepath.Join(file, "x")},
	} {
		if _, _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v: %v, want %s", args, err, want)
		}
	}
	for what, args := range map[string][]string{"GET /tables": {"table"}, "GET /workflows": {"workflow"}, "GET /workflows/id-R": {"workflow", "Report"}, "GET /apps": {"app"}, "GET /projects": {"table"}, "GET /projects/p1": {"table"},
		"GET /apps/a1": {"app"}} {
		srv.refuse = what
		if out, _, err := run(t, append([]string{"export"}, args...)...); err == nil || err.Error() != "broken" || out != "" {
			t.Errorf("%s fails: %v %q", what, err, out)
		}
	}
	srv = newShelf(t)
	for want, args := range map[string][]string{
		"there is nothing to export: the workspace Shop has no workflow, table or app": {"export"},
		"there is nothing to export: the workspace Shop has no app":                    {"app", "export"},
		"there is nothing to export: the project Billing has no table":                 {"export", "table", "--project", "billing"},
	} {
		if _, _, err := run(t, args...); err == nil || err.Error() != want {
			t.Errorf("%v: %v, want %s", args, err, want)
		}
	}
	// The shell completes the kinds.
	if out, _, _ := run(t, "__complete", "export", ""); !strings.HasPrefix(out, "table\nworkflow\napp\n") {
		t.Errorf("completes %q", out)
	}
	if out, _, _ := run(t, "__complete", "export", "table", ""); strings.Contains(out, "workflow") {
		t.Errorf("completes a kind twice: %q", out)
	}
}

// explain needs no server for the files; the types of step are the server's.
func TestExplain(t *testing.T) {
	scratch(t)
	for word, want := range map[string]string{"": explains + "\n", "workflow": manifest.Reference, "Workflows": manifest.Reference, "table": manifest.TableReference, "apps": manifest.AppReference} {
		if out, _, err := run(t, append([]string{"explain"}, strings.Fields(word)...)...); err != nil || out != want {
			t.Errorf("explain %s: %d characters, %v", word, len(out), err)
		}
	}
	if _, _, err := run(t, "explain", "types"); err == nil || !strings.Contains(err.Error(), "not logged in") {
		t.Errorf("the types without a server: %v", err)
	}
	play(t, map[string]string{"GET /node-types": `[{"type":"http.request","displayName":"HTTP request","category":"internet"},{"type":"http.respond","displayName":"Answer","category":"internet"}]`})
	if out, _, err := run(t, "explain", "types"); err != nil || !strings.Contains(out, "http.request") || !strings.Contains(out, "http.respond") {
		t.Errorf("types: %v\n%s", err, out)
	}
	if out, _, err := run(t, "explain", "HTTP.request"); err != nil || !strings.Contains(out, "http.request") || strings.Contains(out, "http.respond") {
		t.Errorf("one type: %v\n%s", err, out)
	}
	for word, want := range map[string]string{
		"http":      `there is no type of step "http"; near it: http.request, http.respond`,
		"container": `there is no type of step "container" (capiflow explain types lists them)`,
	} {
		if _, _, err := run(t, "explain", word); err == nil || err.Error() != want {
			t.Errorf("explain %s: %v", word, err)
		}
	}
	play(t, map[string]string{"GET /node-types": refusing(500, "broken")})
	if _, _, err := run(t, "explain", "types"); err == nil || err.Error() != "broken" {
		t.Errorf("no answer: %v", err)
	}
}
