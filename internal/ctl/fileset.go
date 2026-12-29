package ctl

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/capikit/capiflow/internal/manifest"
	"github.com/capikit/capiflow/internal/nodes"
)

// MaxDocuments is the most that is applied at once.
const MaxDocuments = 500

// ApplyFiles applies files that belong together (the folder of a repository
// that a workflow's step applies). They are read and checked as a whole first,
// so nothing has changed when one of them is refused; then they are applied in
// the order that lets each find what it uses, and their workflows are
// published. dryRun only says what would change. The answer has one entry for
// each thing the files describe, also those applied before an error.
func ApplyFiles(ctx context.Context, c *Client, files []nodes.File, dryRun bool) ([]nodes.Applied, error) {
	s, err := readDocuments(files)
	if err != nil {
		return nil, err
	}
	o := applyOptions{publish: true}
	list, err := s.check(ctx, c, o)
	if err != nil {
		return nil, err
	}
	if !dryRun {
		list, err = s.apply(ctx, c, o)
	}
	out := make([]nodes.Applied, 0, len(list))
	for _, a := range list {
		out = append(out, nodes.Applied{File: a.File, Kind: a.Kind, Name: a.Name, Action: a.Action, Changes: a.Changes, Notes: a.Notes, Version: a.Version})
	}
	return out, err
}

// fileDoc is one document of the files.
type fileDoc struct {
	manifest.Document
	file string
	n    int    // which one of the file; 0 when it is the only one
	kind string // table, workflow or app
	name string
	// onError is the workflow that a workflow has called when it fails.
	onError string
	found   Applied // what applying it changes, once that was asked
}

func (d *fileDoc) ref() string { return d.kind + "/" + d.name }

// place is where the document is, for people.
func (d *fileDoc) place() string {
	if d.n > 0 {
		return fmt.Sprintf("%s, document %d", d.file, d.n)
	}
	return d.file
}

// refused says what is wrong with the document and where to find it, a line for
// each thing.
func (d *fileDoc) refused(err error) error {
	at := d.place()
	if d.name != "" {
		at += " (" + d.ref() + ")"
	}
	var several mistakes
	if !errors.As(err, &several) {
		return fmt.Errorf("%s: %w", at, err)
	}
	var lines []error
	for _, m := range several {
		lines = append(lines, fmt.Errorf("%s: %s", at, m))
	}
	return errors.Join(lines...)
}

// read tells what the document describes.
func (d *fileDoc) read() (err error) {
	text, file := d.Placed(), d.file
	if file == standardInput {
		file = "-"
	}
	if d.kind, err = kindOf(text, file); err != nil {
		return err
	}
	switch d.kind {
	case "table":
		t, err := manifest.ParseTable(text)
		d.name = t.Table
		return err
	case "app":
		a, err := manifest.ParseApp(text)
		d.name = a.Slug
		return err
	}
	m, found := manifest.Parse(text)
	if m != nil {
		d.name = strings.TrimSpace(m.Workflow)
		if m.Settings != nil {
			d.onError = strings.ToLower(strings.TrimSpace(m.Settings.ErrorWorkflow))
		}
	}
	var wrong mistakes
	for _, p := range manifest.Errors(found) {
		wrong = append(wrong, p.String())
	}
	if len(wrong) > 0 {
		return wrong
	}
	return nil
}

// fileSet is the documents of the files, in the order they are applied in.
type fileSet struct {
	docs   []*fileDoc
	tables []string // the ones the files make: using one is no mistake
}

// readDocuments reads every document, and says at once everything that keeps
// one from being understood. A thing described twice is refused: which one
// counts would be left to chance.
func readDocuments(files []nodes.File) (*fileSet, error) {
	s := &fileSet{}
	var bad []error
	seen := map[string]*fileDoc{}
	total := 0
	for _, f := range files {
		docs := manifest.Split(f.Data)
		if total += len(docs); total > MaxDocuments {
			return nil, fmt.Errorf("%s: the files describe more than %d things", f.Name, MaxDocuments)
		}
		for i, doc := range docs {
			d := &fileDoc{Document: doc, file: f.Name}
			if len(docs) > 1 {
				d.n = i + 1
			}
			if err := d.read(); err != nil {
				bad = append(bad, d.refused(err))
				continue
			}
			key := d.ref()
			if d.kind == "workflow" { // each project may have one of that name
				key += "\n" + strings.ToLower(fileProject(doc.Text))
			}
			if first := seen[key]; first != nil {
				bad = append(bad, d.refused(fmt.Errorf("%s describes it too; keep one of them", first.place())))
				continue
			}
			seen[key] = d
			s.docs = append(s.docs, d)
			s.tables = append(s.tables, tablesMade(d.kind, doc.Text)...)
		}
	}
	if len(bad) > 0 {
		return nil, errors.Join(bad...)
	}
	if len(s.docs) == 0 {
		return nil, errors.New("the files are empty: write in them what the workspace should have (table: …, workflow: …, app: …)")
	}
	s.order()
	return s, nil
}

// order puts the documents in the order that lets each find what it uses:
// tables, workflows, apps, and a workflow after the ones it names.
func (s *fileSet) order() {
	flows := s.workflows()
	done := map[*fileDoc]bool{}
	var sorted []*fileDoc
	var put func(d *fileDoc)
	put = func(d *fileDoc) {
		if done[d] {
			return
		}
		done[d] = true
		if d.kind == "workflow" {
			var root yaml.Node
			_ = yaml.Unmarshal(d.Text, &root) // it was read before
			for _, text := range texts(&root) {
				if other := flows[strings.ToLower(strings.TrimSpace(text))]; other != nil {
					put(other)
				}
			}
		}
		sorted = append(sorted, d)
	}
	for _, d := range s.docs {
		put(d)
	}
	sort.SliceStable(sorted, func(i, j int) bool { return manifest.Rank(sorted[i].kind) < manifest.Rank(sorted[j].kind) })
	s.docs = sorted
}

// workflows are the workflows of the files by name, whatever its capitals.
func (s *fileSet) workflows() map[string]*fileDoc {
	out := map[string]*fileDoc{}
	for _, d := range s.docs {
		if d.kind == "workflow" {
			out[strings.ToLower(d.name)] = d
		}
	}
	return out
}

// texts are the values written in a YAML tree.
func texts(n *yaml.Node) []string {
	var out []string
	if n.Kind == yaml.ScalarNode {
		out = append(out, n.Value)
	}
	for _, c := range n.Content {
		out = append(out, texts(c)...)
	}
	return out
}

// check asks what applying the files would change, or says everything that
// would be refused.
func (s *fileSet) check(ctx context.Context, c *Client, o applyOptions) ([]Applied, error) {
	o.dryRun, o.tables = true, s.tables
	var bad []error
	var list []Applied
	before := map[string]bool{} // the workflows applied before this one
	for _, d := range s.docs {
		a, err := c.apply(ctx, d.kind, d.Placed(), o)
		if before[d.onError] && noErrorWorkflow(err) {
			a, err = c.comesWith(ctx, d)
		}
		if d.kind == "workflow" {
			before[strings.ToLower(d.name)] = true
		}
		if err != nil {
			bad = append(bad, d.refused(err))
			continue
		}
		a.File, d.found = d.file, a
		list = append(list, a)
	}
	return list, errors.Join(bad...)
}

// noErrorWorkflow reports whether all that the server says against a workflow
// is that the one it has called when it fails is not there.
func noErrorWorkflow(err error) bool {
	var m mistakes
	return errors.As(err, &m) && len(m) == 1 && strings.Contains(m[0], "settings.error_workflow: there is no workflow")
}

// comesWith answers for a workflow that is right once its error workflow, which
// comes with it, is there.
func (c *Client) comesWith(ctx context.Context, d *fileDoc) (Applied, error) {
	names, err := c.workflowNames(ctx)
	a := Applied{Kind: d.kind, Name: d.name, Action: created, DryRun: true}
	if _, none := names.ID(d.name); none == nil {
		a.Action = updated
	}
	a.say("")
	return a, err
}

// apply makes the changes, once they were checked, and stops at the first that
// is refused. The answer has what was done before it.
func (s *fileSet) apply(ctx context.Context, c *Client, o applyOptions) ([]Applied, error) {
	o.tables = s.tables
	var list []Applied
	for _, d := range s.docs {
		a, err := c.apply(ctx, d.kind, d.Placed(), o)
		if err != nil {
			return list, d.refused(err)
		}
		a.File = d.file
		if d.kind == "workflow" {
			a.Changes = d.found.Changes // the server lists them only when asked what would change
		}
		list = append(list, a)
	}
	return list, nil
}
