package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/manifest"
	"github.com/capikit/capiflow/internal/nodes"
)

// What works on files: apply, diff, export and explain.

func applyCmd() *cobra.Command {
	var files []string
	var output string
	var dryRun bool
	var o applyOptions
	cmd := &cobra.Command{
		Use:   "apply -f FILE|FOLDER|-",
		Short: "Create or change what YAML files describe: workflows, tables, apps",
		Long: `Creates what the files describe, or changes it when it exists: workflows, tables
and apps, several in a file separated by ---. Applying the same file again
changes nothing.

A workflow is found by its name in its project, and it is its draft that changes:
--publish also publishes it and turns its triggers on. An app is found by its
slug, and becomes what the file says. A table gets the columns it lacks; it never
loses columns or rows.

A FOLDER is its files that end in .yaml or .yml; "-" is standard input. All the
files are read and checked together before anything changes, and applied in the
order that lets each find what it uses: tables, workflows, apps.

A setting that a step or a block does not have, and a table that is not there,
are warnings: with --strict they are errors, so a script stops at a typo.

capiflow diff -f shows first what would change, capiflow explain how a file is
written, and capiflow export writes one from what the workspace has. A file that
starts with kind: is for a capibox: capibox apply -f FILE.`,
		Example: `  capiflow apply -f daily-report.yaml
  capiflow apply -f daily-report.yaml --publish
  capiflow apply -f flows/                       # every file of the folder
  capiflow apply -f flows/*.yaml --strict        # all those the shell finds
  capiflow apply -f daily-report.yaml --dry-run  # as capiflow diff -f daily-report.yaml
  capiflow export app quotes --context staging | capiflow apply --context prod -f -`,
		Args: cobra.ArbitraryArgs, // files too: what the shell makes of flows/*.yaml
		RunE: func(cmd *cobra.Command, args []string) error {
			set, c, list, err := checkFiles(cmd.Context(), append(files, args...), o)
			if err != nil {
				return err
			}
			if !dryRun {
				if list, err = set.apply(cmd.Context(), c, o); err != nil && len(list) > 0 {
					err = fmt.Errorf("%w\nwhat is listed above was done before it", err)
				}
			}
			if perr := printApplied(list, output); perr != nil {
				return perr
			}
			if drafts := slices.ContainsFunc(list, func(a Applied) bool { return a.Kind == "workflow" && a.Action != unchanged }); drafts && !o.publish && !dryRun {
				fmt.Fprintln(stderr, "Note: a workflow runs as it was last published: add --publish, or capiflow workflow publish NAME")
			}
			return err
		},
	}
	filesFlag(cmd, &files)
	cmd.Flags().BoolVar(&o.publish, "publish", false, "also publish the workflows and turn their triggers on")
	strictFlag(cmd, &o)
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "only show what would change (the same as capiflow diff)")
	cmd.Flags().StringVarP(&output, "output", "o", "", "what changed as yaml or json")
	return cmd
}

func diffCmd() *cobra.Command {
	var files []string
	var output string
	var o applyOptions
	cmd := &cobra.Command{
		Use:   "diff -f FILE|FOLDER|-",
		Short: "Show what capiflow apply would change, without changing it",
		Long: `Compares files with what the workspace has: what would be created or updated
and, for what exists, each field that differs: + added, - removed, ~ changed. A
workflow is compared with its draft. Secrets are never shown.

It also checks the files: one that capiflow apply would refuse is an error here.`,
		Example: `  capiflow diff -f daily-report.yaml
  capiflow diff -f flows/ --strict
  capiflow diff -f quotes.yaml -o json`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, _, list, err := checkFiles(cmd.Context(), append(files, args...), o)
			if err != nil {
				return err
			}
			return printApplied(list, output)
		},
	}
	filesFlag(cmd, &files)
	strictFlag(cmd, &o)
	cmd.Flags().StringVarP(&output, "output", "o", "", "yaml or json")
	return cmd
}

func filesFlag(cmd *cobra.Command, files *[]string) {
	cmd.Flags().StringArrayVarP(files, "file", "f", nil, "a `FILE`, a folder of .yaml and .yml files, or - for standard input (repeat for several)")
	_ = cmd.MarkFlagFilename("file", "yaml", "yml")
}

func strictFlag(cmd *cobra.Command, o *applyOptions) {
	cmd.Flags().BoolVar(&o.strict, "strict", false, "refuse a file that has warnings: a setting that does not exist, a table that is not there")
}

// checkFiles reads the files that a command names and asks the server what
// applying them would change. Nothing has changed when one is refused.
func checkFiles(ctx context.Context, names []string, o applyOptions) (*fileSet, *Client, []Applied, error) {
	files, err := openFiles(names)
	if err != nil {
		return nil, nil, nil, err
	}
	set, err := readDocuments(files)
	if err != nil {
		return nil, nil, nil, err
	}
	c, err := connect()
	if err != nil {
		return nil, nil, nil, err
	}
	list, err := set.check(ctx, c, o)
	return set, c, list, err
}

// printApplied says what applying the files changed, or would change.
func printApplied(list []Applied, output string) error {
	if forPrograms(output) {
		return render(output, list, nil)
	}
	for _, a := range list {
		for _, n := range a.Notes {
			fmt.Fprintf(stderr, "%s: %s\n", a.File, n)
		}
	}
	for _, a := range list {
		fmt.Println(a.Message)
		if a.Action == updated {
			for line := range strings.Lines(changes.Text(a.Changes)) {
				fmt.Print("  " + line)
			}
		}
	}
	return nil
}

// standardInput is how messages call the file "-".
const standardInput = "standard input"

// openFiles reads the files named, those of a folder in its place, and says at
// once which cannot be read.
func openFiles(names []string) ([]nodes.File, error) {
	if len(names) == 0 {
		return nil, errors.New("name a file or a folder with -f (-f - for standard input)")
	}
	names, err := openFolders(names)
	if err != nil {
		return nil, err
	}
	var files []nodes.File
	var bad []error
	for _, name := range names {
		data, err := readInput(name)
		if err != nil {
			bad = append(bad, err)
			continue
		}
		if name == "-" {
			name = standardInput
		}
		files = append(files, nodes.File{Name: name, Data: data})
	}
	return files, errors.Join(bad...)
}

// openFolders puts in the place of each folder its YAML files, by name. As in
// the server's manifests folder, hidden files are left out, and so is what is
// in folders inside it.
func openFolders(names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		info, err := os.Stat(name)
		if name == "-" || err != nil || !info.IsDir() {
			out = append(out, name) // reading it says what is wrong with it
			continue
		}
		entries, err := os.ReadDir(name)
		if err != nil {
			return nil, err
		}
		var found, inside []string
		for _, e := range entries {
			path := filepath.Join(name, e.Name())
			ext := strings.ToLower(filepath.Ext(path))
			info, err := os.Stat(path) // a link counts as what it leads to
			switch {
			case strings.HasPrefix(e.Name(), ".") || err != nil:
			case info.IsDir():
				inside = append(inside, path)
			case info.Mode().IsRegular() && (ext == ".yaml" || ext == ".yml"):
				found = append(found, path)
			}
		}
		more := ""
		if len(inside) > 0 {
			more = "folders inside it are not read, name them too: -f " + strings.Join(inside, " -f ")
		}
		if len(found) == 0 {
			return nil, errors.New(strings.TrimSuffix("no .yaml or .yml file in "+name+"; "+more, "; "))
		}
		if more != "" {
			fmt.Fprintf(stderr, "Note: %s: %s\n", name, more)
		}
		out = append(out, found...)
	}
	// The same file may be named twice: by itself and by its folder.
	seen := map[string]bool{}
	return slices.DeleteFunc(out, func(name string) bool {
		name = filepath.Clean(name)
		again := seen[name]
		seen[name] = true
		return again
	}), nil
}

// fileKinds are the kinds of thing a file describes, in the order they are
// applied in.
var fileKinds = []string{"table", "workflow", "app"}

func exportCmd() *cobra.Command {
	var out, projectName string
	cmd := &cobra.Command{
		Use:   "export [workflow|table|app [NAME]]",
		Short: "Print what the workspace has as a YAML file: all of it, a kind or one thing",
		Long: `Prints workflows, tables and apps as the file that capiflow apply takes back: to
keep in git, to review, or to make the same in another workspace or server.
Alone, it prints everything the workspace has.

A workflow is its draft. Connections, and the workflows that a step or an app
calls, are there by name. The secrets of connections, and the secret settings of
steps, stay on the server. The rest is as it was typed: when a header or an
address has what looks like a key, the command names the step, so that you can
put the key in a connection.

A table is its columns, without the rows: capiflow table export writes those.`,
		Example: `  capiflow export -o everything.yaml
  capiflow export --project Billing -o billing.yaml
  capiflow export workflow                      # every workflow
  capiflow export workflow "Daily report" -o daily-report.yaml
  capiflow export table quotes`,
		Args: cobra.MaximumNArgs(2),
		ValidArgsFunction: func(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return fileKinds, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name := "", ""
			if len(args) > 0 {
				kind = strings.TrimSuffix(strings.ToLower(args[0]), "s")
				if !slices.Contains(fileKinds, kind) {
					return fmt.Errorf("there is no kind %q (there are: %s); a workflow of that name: capiflow export workflow %s", args[0], strings.Join(fileKinds, ", "), quoted(args[0]))
				}
			}
			if len(args) > 1 {
				name = args[1]
			}
			return export(cmd.Context(), kind, name, projectName, out)
		},
	}
	outFlag(cmd, &out)
	cmd.Flags().StringVar(&projectName, "project", "", "only what is in this project")
	return cmd
}

// exportOf is capiflow export for the things of a kind, in its group.
func exportOf(kind string) *cobra.Command {
	var out, projectName string
	example := map[string]string{"workflow": "Daily report", "app": "quotes"}[kind]
	cmd := &cobra.Command{
		Use:   "export [NAME]",
		Short: "Print " + map[string]string{"workflow": "a workflow", "app": "an app"}[kind] + " as a YAML file for capiflow apply; every one without NAME",
		Long: `The same as capiflow export ` + kind + `: see capiflow export --help for what is in the
file and what stays on the server.`,
		Example: "  capiflow " + kind + " export " + quoted(example) + " -o " + strings.ToLower(strings.ReplaceAll(example, " ", "-")) + ".yaml",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return export(cmd.Context(), kind, strings.Join(args, ""), projectName, out)
		},
	}
	outFlag(cmd, &out)
	cmd.Flags().StringVar(&projectName, "project", "", "only those of this project")
	return cmd
}

// export writes what the workspace has as a file: of a kind or, with kind "",
// of all; the one named, or every one.
func export(ctx context.Context, kind, name, projectName, out string) error {
	c, err := connect()
	if err != nil {
		return err
	}
	var in project // "" is every project
	if projectName != "" {
		if in, err = c.project(ctx, projectName); err != nil {
			return err
		}
	}
	var docs [][]byte
	for _, k := range fileKinds {
		if kind != "" && k != kind {
			continue
		}
		do := map[string]func(ctx context.Context, name, projectID string) ([][]byte, error){
			"table": c.exportTables, "workflow": c.exportWorkflows, "app": c.exportApps}[k]
		more, err := do(ctx, name, in.ID)
		if err != nil {
			return err
		}
		docs = append(docs, more...)
	}
	if len(docs) == 0 {
		what, where := "workflow, table or app", "the workspace "+c.workspaceName()
		if kind != "" {
			what = kind
		}
		if in.ID != "" {
			where = "the project " + in.Name
		}
		return fmt.Errorf("there is nothing to export: %s has no %s", where, what)
	}
	return writeOut(out, bytes.NewReader(bytes.Join(docs, []byte("---\n"))))
}

// exportTables writes the table named, or every one of a project ("" for all).
func (c *Client) exportTables(ctx context.Context, name, projectID string) ([][]byte, error) {
	var list []tableInfo
	var err error
	if name != "" {
		list = make([]tableInfo, 1)
		list[0], err = c.table(ctx, name)
	} else {
		err = c.Do(ctx, "GET", c.ws("/tables"+projectQuery(projectID)), nil, &list)
	}
	if err != nil {
		return nil, err
	}
	place, err := c.places(ctx, list)
	if err != nil {
		return nil, err
	}
	var docs [][]byte
	for _, t := range list {
		m := manifest.Table{Table: t.Name, Columns: t.Columns}
		m.Project, m.Folder = place(t)
		doc, err := manifest.ExportTable(m)
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func (c *Client) exportWorkflows(ctx context.Context, name, projectID string) ([][]byte, error) {
	list, err := c.workflows(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if name != "" {
		w, err := oneWorkflow(list, name)
		if err != nil {
			return nil, err
		}
		list = []workflow{w}
	}
	var docs [][]byte
	for _, w := range list {
		var doc []byte
		if err := c.Do(ctx, "GET", c.ws(workflowPath(w.ID)+"/export"), nil, &doc); err != nil {
			return nil, err
		}
		if m, _ := manifest.Parse(doc); m != nil {
			for _, key := range m.TypedKeys() {
				fmt.Fprintf(stderr, "Note: workflow %q, %s looks like a key, and is in the file as it was typed; a connection keeps it on the server\n", w.Name, key)
			}
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

func (c *Client) exportApps(ctx context.Context, name, projectID string) ([][]byte, error) {
	var list []app
	if name != "" {
		a, err := c.app(ctx, name)
		if err != nil {
			return nil, err
		}
		list = append(list, a)
	} else if err := c.Do(ctx, "GET", c.ws("/apps"+projectQuery(projectID)), nil, &list); err != nil || len(list) == 0 {
		return nil, err
	}
	workflows, err := c.workflowNames(ctx)
	if err != nil {
		return nil, err
	}
	projectOf, err := c.projectNames(ctx)
	if err != nil {
		return nil, err
	}
	var docs [][]byte
	for _, a := range list {
		var whole domain.App
		if err := c.Do(ctx, "GET", c.ws(appPath(a.ID)), nil, &whole); err != nil {
			return nil, err
		}
		doc, err := manifest.ExportApp(whole, workflows.Name)
		if name := projectOf(whole.ProjectID); err == nil && name != "-" {
			doc, err = inProject(doc, name)
		}
		if err != nil {
			return nil, err
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

// explains is what capiflow explain tells about.
const explains = `  capiflow explain workflow      workflow files, field by field
  capiflow explain table         table files
  capiflow explain app           app files and every block
  capiflow explain types         every type of step, by category
  capiflow explain http.request  one type of step: its settings and an example`

func explainCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "explain [workflow|table|app|types|TYPE]",
		Short: "How the files are written, and what each type of step does",
		Long: `Prints the reference of the files that capiflow apply takes, and of the steps of
a workflow:

` + explains + `

The files are explained without asking a server. The types of step are those of
the server in use: its modules add more (capiflow module).`,
		Example: `  capiflow explain workflow
  capiflow explain types
  capiflow explain http.request`,
		Args:      cobra.MaximumNArgs(1),
		ValidArgs: []string{"workflow", "table", "app", "types"},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				fmt.Println(explains)
				return nil
			}
			what := strings.ToLower(args[0])
			switch strings.TrimSuffix(what, "s") {
			case "workflow":
				fmt.Print(manifest.Reference)
				return nil
			case "table":
				fmt.Print(manifest.TableReference)
				return nil
			case "app":
				fmt.Print(manifest.AppReference)
				return nil
			}
			c, err := connectServer()
			if err != nil {
				return err
			}
			var types []nodes.Descriptor
			if err := c.Do(cmd.Context(), "GET", "/node-types", nil, &types); err != nil {
				return err
			}
			if what == "types" || what == "type" {
				fmt.Print(manifest.ExplainTypes(types))
				return nil
			}
			var near []string
			for _, t := range types {
				if strings.EqualFold(t.Type, what) {
					fmt.Print(manifest.ExplainType(t))
					return nil
				}
				if strings.Contains(strings.ToLower(t.Type), what) {
					near = append(near, t.Type)
				}
			}
			if len(near) > 0 {
				return fmt.Errorf("there is no type of step %q; near it: %s", args[0], strings.Join(near, ", "))
			}
			return fmt.Errorf("there is no type of step %q (capiflow explain types lists them)", args[0])
		},
	}
}
