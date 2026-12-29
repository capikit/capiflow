package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/manifest"
	"github.com/capikit/capiflow/internal/userdata"
)

// What applying one document does: a table, a workflow or an app, through the
// REST API. What is applied together is in fileset.go.

// Applied is what applying one document did, or would do in a dry run.
type Applied struct {
	File string `json:"file,omitempty"`
	Kind string `json:"kind"` // table, workflow or app
	Name string `json:"name"`
	// Action is created, updated or unchanged.
	Action  string           `json:"action"`
	DryRun  bool             `json:"dryRun,omitempty"`
	Version int              `json:"version,omitempty"` // the one a workflow was published as
	Changes []changes.Change `json:"changes,omitempty"`
	// Notes are what the person who wrote the file should look at, a line
	// each ("warning: …").
	Notes   []string `json:"notes,omitempty"`
	Message string   `json:"-"` // what happened, in a sentence
}

const (
	created   = "created"
	updated   = "updated"
	unchanged = "unchanged"
)

// say writes the message: what happened to the thing, or would happen, and
// more.
func (a *Applied) say(more string) {
	does := a.Action
	if a.DryRun && does != unchanged {
		does = "would be " + does
	}
	a.Message = fmt.Sprintf("%s %q %s%s", a.Kind, a.Name, does, more)
}

// decide sets the action from what differs.
func (a *Applied) decide() {
	if a.Action = unchanged; len(a.Changes) > 0 {
		a.Action = updated
	}
}

// warn notes what the person who wrote the file should look at. When the file
// is applied strictly, it is refused for it.
func (a *Applied) warn(o applyOptions, notes ...string) error {
	if o.strict && len(notes) > 0 {
		return mistakes(notes)
	}
	for _, n := range notes {
		a.Notes = append(a.Notes, "warning: "+n)
	}
	return nil
}

// mistakes are the things that are wrong with a document.
type mistakes []string

func (m mistakes) Error() string { return strings.Join(m, "; ") }

// applyOptions are how documents are applied.
type applyOptions struct {
	publish bool // also publish a workflow and turn its triggers on
	dryRun  bool // only say what would change
	strict  bool // refuse what has warnings
	// tables are the ones that other files of the same command make: to use
	// one is no mistake, even before it is there.
	tables []string
}

// Apply applies one document (a table, a workflow or an app) through the REST
// API, the way capiflow apply does. publish also publishes a workflow and turns
// its triggers on; dryRun only says what would change.
func Apply(ctx context.Context, c *Client, data []byte, publish, dryRun bool) (Applied, error) {
	kind, err := kindOf(data, "FILE")
	if err != nil {
		return Applied{}, err
	}
	return c.apply(ctx, kind, data, applyOptions{publish: publish, dryRun: dryRun})
}

// kindOf says what a document describes: a table, a workflow or an app. One
// that a capibox applies is refused, with the command that applies its file.
func kindOf(text []byte, file string) (string, error) {
	kind, err := manifest.Kind(text)
	if err != nil || kind != manifest.ForCapibox {
		return kind, err
	}
	return "", manifest.OfCapibox(text, quoted(file))
}

// apply applies one document of a kind that kindOf gives.
func (c *Client) apply(ctx context.Context, kind string, data []byte, o applyOptions) (Applied, error) {
	a := Applied{Kind: kind, DryRun: o.dryRun}
	do := c.applyWorkflow
	switch kind {
	case "table":
		do = c.applyTable
	case "app":
		do = c.applyApp
	}
	err := do(ctx, &a, data, o)
	return a, err
}

// applyWorkflow sends a workflow file to the server, which reads it, checks it
// and saves it as the workflow's draft.
func (c *Client) applyWorkflow(ctx context.Context, a *Applied, data []byte, o applyOptions) error {
	q := url.Values{}
	for name, on := range map[string]bool{"publish": o.publish, "dry_run": o.dryRun, "strict": o.strict} {
		if on {
			q.Set(name, "1")
		}
	}
	if len(o.tables) > 0 {
		q.Set("tables", strings.Join(o.tables, ","))
	}
	var res struct {
		Workflow struct {
			Name string `json:"name"`
		} `json:"workflow"`
		Created bool `json:"created"`
		Changed bool `json:"changed"`
		// Publishes: what runs is not what the file says, so the workflow is
		// published, or would be.
		Publishes bool `json:"publishes"`
		Published struct {
			Number int `json:"number"`
		} `json:"published"`
		Changes  []changes.Change   `json:"changes"`
		Problems []manifest.Problem `json:"problems"`
	}
	err := c.Do(ctx, "POST", c.ws("/workflows/apply?"+q.Encode()), data, &res)
	var wrong mistakes
	for _, p := range res.Problems {
		if p.Warning {
			a.Notes = append(a.Notes, "warning: "+p.String())
		} else {
			wrong = append(wrong, p.String())
		}
	}
	if len(wrong) > 0 {
		return wrong
	}
	if err != nil {
		return err
	}
	a.Name, a.Action, a.Changes, a.Version = res.Workflow.Name, unchanged, res.Changes, res.Published.Number
	switch {
	case res.Created:
		a.Action = created
	case res.Changed:
		a.Action = updated
		if o.dryRun && len(a.Changes) == 0 {
			a.Notes = append(a.Notes, "note: what differs is not shown: a secret, or something the file does not say")
		}
	}
	switch {
	case a.Version > 0:
		a.say(fmt.Sprintf(", published as version %d", a.Version))
	case res.Publishes && a.Action == unchanged:
		a.say(", and would be published")
	case res.Publishes:
		a.say(" and published")
	default:
		a.say("")
	}
	if res.Publishes && a.Action == unchanged {
		a.Action = updated // the draft is as the file says, and what runs is not
	}
	return nil
}

// applyTable creates the table of a file, or adds the columns it lacks and,
// when the file names a project, moves it there. It never takes out columns or
// rows.
func (c *Client) applyTable(ctx context.Context, a *Applied, data []byte, o applyOptions) error {
	t, err := manifest.ParseTable(data)
	if err != nil {
		return err
	}
	a.Name, a.Action = t.Table, created
	projectID, folderID, err := c.tablePlace(ctx, t.Project, t.Folder)
	if err != nil {
		return err
	}
	cur, err := c.table(ctx, t.Table)
	if missing(err) {
		a.say("")
		if err := checkColumns(t.Columns); err != nil || o.dryRun {
			return err
		}
		body := map[string]any{"name": t.Table, "columns": t.Columns, "projectId": projectID, "folderId": folderID}
		return c.Do(ctx, "POST", c.ws("/tables"), body, nil)
	}
	if err != nil {
		return err
	}
	body := map[string]any{}
	var add []manifest.TableColumn
	var notes []string
	for _, col := range t.Columns {
		i := slices.IndexFunc(cur.Columns, func(has manifest.TableColumn) bool { return has.Name == col.Name })
		switch {
		case i < 0:
			add = append(add, col)
			a.Changes = append(a.Changes, changes.Change{Field: "columns." + col.Name, After: col.Type})
		case col.Type != "" && col.Type != cur.Columns[i].Type:
			notes = append(notes, fmt.Sprintf("the column %s stays %s: applying a file does not change the type of a column", col.Name, cur.Columns[i].Type))
		}
	}
	if err := checkColumns(add); err != nil {
		return err
	}
	if len(add) > 0 {
		body["add"] = add
	}
	if t.Project != "" && (projectID != cur.ProjectID || folderID != cur.FolderID) {
		body["projectId"], body["folderId"] = projectID, folderID
		to := tableInfo{ProjectID: projectID, FolderID: folderID}
		place, err := c.places(ctx, []tableInfo{cur, to})
		if err != nil {
			return err
		}
		project, folder := place(cur)
		newProject, newFolder := place(to)
		a.differ("project", project, newProject)
		a.differ("folder", folder, newFolder)
	}
	a.decide()
	a.say("")
	if err := a.warn(o, notes...); err != nil || o.dryRun || a.Action == unchanged {
		return err
	}
	return c.Do(ctx, "PATCH", c.ws(tablePath(t.Table)), body, nil)
}

// differ notes a field whose value is another, "" standing for none.
func (a *Applied) differ(field, before, after string) {
	if before == after {
		return
	}
	ch := changes.Change{Field: field}
	if before != "" {
		ch.Before = before
	}
	if after != "" {
		ch.After = after
	}
	a.Changes = append(a.Changes, ch)
}

// checkColumns checks the columns that a file adds as the server will, so that
// a dry run refuses them too.
func checkColumns(add []manifest.TableColumn) error {
	cols := make([]userdata.Column, len(add))
	for i, col := range add {
		cols[i] = userdata.Column{Name: col.Name, Type: userdata.ColumnType(col.Type)}
	}
	return userdata.CheckColumns(cols)
}

// missing reports whether an error says that there is no such thing.
func missing(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

// applyApp creates the app of a file, or makes the one with its slug what the
// file says.
func (c *Client) applyApp(ctx context.Context, a *Applied, data []byte, o applyOptions) error {
	want, err := manifest.ParseApp(data)
	if err != nil {
		return err
	}
	a.Name, a.Action = want.Slug, created
	if want.Domain, err = domain.AppHost(want.Domain); err != nil {
		return err
	}
	// Without project: it stays where it is, and a new one is in none.
	if name := fileProject(data); name != "" {
		p, err := c.project(ctx, name)
		if err != nil {
			return err
		}
		want.ProjectID = p.ID
	}
	notes, err := c.appNotes(ctx, want, o.tables)
	if err != nil {
		return err
	}
	if err := a.warn(o, notes...); err != nil {
		return err
	}
	var cur app
	had := "" // the address it had
	switch err := c.Do(ctx, "GET", c.ws(appPath(want.Slug)), nil, &cur); {
	case missing(err):
		a.say("")
		if o.dryRun {
			return nil
		}
		if err := c.Do(ctx, "POST", c.ws("/apps"), want, &cur); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		had = cur.Domain
		if err := c.compareApps(ctx, a, cur.App, want); err != nil {
			return err
		}
		if a.Action == updated && !o.dryRun {
			var now app
			if err := c.Do(ctx, "PUT", c.ws(appPath(cur.ID)), want, &now); err != nil {
				return err
			}
			cur = now
		}
	}
	a.say(", at " + c.opensAt(cur))
	if cur.Domain != had {
		a.Notes = append(a.Notes, "note: capiflow app address "+quoted(cur.Slug)+" says whether it opens at "+cur.Domain)
	}
	return nil
}

// compareApps notes what differs between the app there is and the one of a
// file, as their files say them.
func (c *Client) compareApps(ctx context.Context, a *Applied, cur, want domain.App) error {
	names, err := c.workflowNames(ctx)
	if err != nil {
		return err
	}
	var found []changes.Change
	before, err := manifest.ExportApp(cur, func(ref string) string {
		if names.OrSame(ref) != ref { // its workflow was not there yet when the app was saved
			found = append(found, changes.Change{Field: "workflow", After: ref})
		}
		return names.Name(ref)
	})
	if err != nil {
		return err
	}
	if want.Domain == "" { // it keeps the one it has
		want.Domain = cur.Domain
	}
	after, err := manifest.ExportApp(want, func(ref string) string { return names.Name(names.OrSame(ref)) })
	if err != nil {
		return err
	}
	if a.Changes, err = manifest.Changes(before, after); err != nil {
		return err
	}
	if len(a.Changes) == 0 {
		a.Changes = found
	}
	if want.ProjectID != "" && want.ProjectID != cur.ProjectID {
		nameOf, err := c.projectNames(ctx)
		if err != nil {
			return err
		}
		a.differ("project", strings.TrimPrefix(nameOf(cur.ProjectID), "-"), nameOf(want.ProjectID))
	}
	a.decide()
	return nil
}

// appNotes says what a person would miss in an app: settings that its blocks do
// not have, links that lead nowhere, tables that are not there. coming are the
// tables that the other files of the command make.
func (c *Client) appNotes(ctx context.Context, a domain.App, coming []string) ([]string, error) {
	notes := domain.AppNotes(a)
	if len(manifest.AppMissingTables(a, coming)) == 0 {
		return notes, nil
	}
	var have []tableInfo
	if err := c.Do(ctx, "GET", c.ws("/tables"), nil, &have); err != nil {
		return nil, err
	}
	all := slices.Clone(coming)
	for _, t := range have {
		all = append(all, t.Name)
	}
	return append(notes, manifest.AppMissingTables(a, all)...), nil
}

// tablesMade are the tables that a document makes: a table file, the steps that
// add rows, the forms.
func tablesMade(kind string, text []byte) []string {
	switch kind {
	case "table":
		if t, err := manifest.ParseTable(text); err == nil {
			return []string{t.Table}
		}
	case "app":
		if a, err := manifest.ParseApp(text); err == nil {
			return manifest.AppTablesMade(a)
		}
	case "workflow":
		if m, _ := manifest.Parse(text); m != nil {
			return m.TablesMade()
		}
	}
	return nil
}

// fileProject is the project that a file names, by name: "" for none.
func fileProject(text []byte) string {
	var of struct{ Project string }
	_ = yaml.Unmarshal(text, &of) // what reads the whole file says what is wrong with it
	return strings.TrimSpace(of.Project)
}

// inProject writes the project's name in an app file, under its first line.
func inProject(data []byte, name string) ([]byte, error) {
	line, err := yaml.Marshal(map[string]string{"project": name})
	if err != nil {
		return nil, err
	}
	first, rest, _ := bytes.Cut(data, []byte("\n"))
	return slices.Concat(first, []byte("\n"), line, rest), nil
}
