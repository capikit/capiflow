package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// Projects put the workflows, tables and apps of a workspace in groups. Each
// of these takes --project: in its list, only the project's; when it is
// created or moved, the project it is put in.

// projectQuery is the ?project= of a list ("" when not filtered); the API
// takes a project's id or name, or "none".
func projectQuery(name string) string {
	if name == "" {
		return ""
	}
	return "?project=" + url.QueryEscape(name)
}

// projectFlag adds --project to a list command.
func projectFlag(cmd *cobra.Command, to *string, what string) {
	cmd.Flags().StringVar(to, "project", "", `only the `+what+` of this project ("none": those in no project)`)
}

// project is one as the server lists it, with how much it has.
type project struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Workflows   int       `json:"workflows"`
	Folders     int       `json:"folders"`
	Tables      int       `json:"tables"`
	Apps        int       `json:"apps"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// has says in a line what is in a project.
func (p project) has() string {
	var parts []string
	add := func(n int, one, many string) {
		if n > 0 {
			parts = append(parts, plural(n, one, many))
		}
	}
	add(p.Workflows, "workflow", "workflows")
	add(p.Tables, "table", "tables")
	add(p.Apps, "app", "apps")
	add(p.Folders, "folder", "folders")
	return strings.Join(parts, ", ")
}

func (c *Client) projects(ctx context.Context) ([]project, error) {
	var list []project
	return list, c.Do(ctx, "GET", c.ws("/projects"), nil, &list)
}

// project finds one by its name or id. An empty name is the workspace's first
// project, where the server puts a workflow that names none.
func (c *Client) project(ctx context.Context, ref string) (project, error) {
	list, err := c.projects(ctx)
	switch {
	case err != nil:
		return project{}, err
	case len(list) == 0:
		return project{}, errors.New("the workspace has no project: capiflow workspace project create NAME")
	case ref == "":
		return list[0], nil
	}
	return named(list, ref, kindOfThing{"project", "projects", "capiflow workspace project"},
		func(p project) (string, []string) { return p.ID, []string{p.Name} })
}

// projectNames gives the name of a project by its id: "-" for none.
func (c *Client) projectNames(ctx context.Context) (func(id string) string, error) {
	list, err := c.projects(ctx)
	if err != nil {
		return nil, err
	}
	return func(id string) string {
		for _, p := range list {
			if p.ID == id {
				return p.Name
			}
		}
		return "-"
	}, nil
}

// wholeProject is a project with its folders and workflows.
type wholeProject struct {
	Project   domain.Project  `json:"project"`
	Folders   []domain.Folder `json:"folders"`
	Workflows []workflow      `json:"workflows"`
}

func (c *Client) wholeProject(ctx context.Context, id string) (wholeProject, error) {
	var p wholeProject
	return p, c.Do(ctx, "GET", c.ws("/projects/"+url.PathEscape(id)), nil, &p)
}

func projectCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "project",
		Aliases: []string{"projects"},
		Short:   "Projects: groups of what the workspace has; list, show, create, edit and delete them",
		Long: `Lists the workspace's projects and what each has. A project only puts together
what belongs together: names are unique in the whole workspace, so a workflow
finds a table wherever it is. Put something in one with --project, when it is
created, or move it later:

  capiflow workflow create "Daily report" --project Billing
  capiflow table move quotes --project Billing
  capiflow app move prices --project Billing

Folders are inside a project: capiflow workspace folder.`,
		Example: `  capiflow workspace project
  capiflow workspace project create Billing --description "Invoices and payments"
  capiflow workspace project show Billing
  capiflow workspace project edit Billing --name Finance
  capiflow workspace project delete Finance --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.projects(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "HAS", "DESCRIPTION", "CHANGED")
				for _, p := range list {
					t.row(p.Name, dash(p.has()), dash(p.Description), ago(p.UpdatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(projectShowCmd(), projectCreateCmd(), projectEditCmd(), projectDeleteCmd())
	return cmd
}

func projectShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a project and what is in it",
		Example: `  capiflow workspace project show Billing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			// Read before anything is printed: an error is not half an answer.
			p, err := c.project(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			whole, err := c.wholeProject(cmd.Context(), p.ID)
			if err != nil {
				return err
			}
			var out struct {
				wholeProject
				Tables []tableInfo  `json:"tables"`
				Apps   []domain.App `json:"apps"`
			}
			out.wholeProject = whole
			if err := c.Do(cmd.Context(), "GET", c.ws("/tables"+projectQuery(p.ID)), nil, &out.Tables); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "GET", c.ws("/apps"+projectQuery(p.ID)), nil, &out.Apps); err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, out, nil)
			}
			fmt.Printf("Project:     %s (%s)\n", p.Name, p.ID)
			if p.Description != "" {
				fmt.Printf("Description: %s\n", p.Description)
			}
			fmt.Printf("Changed:     %s\n\n", ago(p.UpdatedAt))
			if len(out.Workflows)+len(out.Tables)+len(out.Apps)+len(out.Folders) == 0 {
				fmt.Println("Nothing is in it yet.")
				return nil
			}
			t := newTable()
			t.head("KIND", "NAME", "FOLDER", "STATE")
			used := map[string]bool{}
			for _, w := range out.Workflows {
				used[w.FolderID] = true
				t.row("workflow", w.Name, dash(domain.FolderPath(out.Folders, w.FolderID)), w.state())
			}
			for _, x := range out.Tables {
				used[x.FolderID] = true
				t.row("table", x.Name, dash(domain.FolderPath(out.Folders, x.FolderID)), plural(int(x.Rows), "row", "rows"))
			}
			for _, a := range out.Apps {
				t.row("app", a.Name, "-", a.Access)
			}
			for _, f := range out.Folders {
				if !used[f.ID] {
					t.row("folder", domain.FolderPath(out.Folders, f.ID), "-", "nothing directly in it")
				}
			}
			t.flush()
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func projectCreateCmd() *cobra.Command {
	var description string
	cmd := &cobra.Command{
		Use:     "create NAME",
		Short:   "Create a project",
		Example: `  capiflow workspace project create Billing --description "Invoices and payments"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var p domain.Project
			if err := c.Do(cmd.Context(), "POST", c.ws("/projects"), map[string]any{"name": args[0], "description": description}, &p); err != nil {
				return err
			}
			fmt.Printf("Created project %q (%s).\n", p.Name, p.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&description, "description", "", "what the project is for")
	return cmd
}

func projectEditCmd() *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:     "edit NAME",
		Short:   "Change a project's name or description",
		Example: `  capiflow workspace project edit Billing --name Finance --description "Invoices"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("description") {
				body["description"] = description
			}
			if len(body) == 0 {
				return errors.New("nothing to change: use --name or --description")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.project(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var out domain.Project
			if err := c.Do(cmd.Context(), "PATCH", c.ws("/projects/"+url.PathEscape(p.ID)), body, &out); err != nil {
				return err
			}
			fmt.Printf("Updated project %q.\n", out.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&description, "description", "", "new description")
	return cmd
}

func projectDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a project and its folders, once nothing else is in it (a workspace keeps at least one)",
		Long: `Deletes a project and its folders. Put its workflows, tables and apps in another
project first (capiflow workflow move NAME --project OTHER), or delete them: with
anything left, the answer says what, and the project stays.`,
		Example: `  capiflow workspace project delete Old --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.project(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "project", p.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws("/projects/"+url.PathEscape(p.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted project %q.\n", p.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
