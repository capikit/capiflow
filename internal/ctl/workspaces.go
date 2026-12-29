package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// "capiflow workspace": the workspaces an account is in, what is done to a
// whole one, and its members, projects, folders and activity log.

func workspaceCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "workspace",
		Aliases: []string{"workspaces", "ws"},
		Short:   "Your workspaces, and the members, projects, folders and activity log of the one in use",
		Long: `Lists your workspaces, * on the one in use. Each holds its own workflows,
tables, apps, connections and all the rest, and its members see only what is in
it. The commands member, project, folder and audit are about the one in use; add
--workspace NAME for another.`,
		Example: `  capiflow workspace
  capiflow workspace create Marketing
  capiflow workspace use Marketing   # switch to it (also: capiflow use Marketing)
  capiflow workspace show            # what the one in use holds
  capiflow workspace edit Marketing --name "Marketing and sales"
  capiflow workspace member add ana@example.com --role editor
  capiflow workspace leave Marketing
  capiflow workspace delete Marketing`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			wss, err := c.workspaces(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, wss, func(t *table) {
				t.head("", "NAME", "ROLE", "ID")
				for _, w := range wss {
					cur := ""
					if w.ID == c.Workspace {
						cur = "*"
					}
					t.row(cur, w.Name, w.Role, w.ID)
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(workspaceShowCmd(), workspaceCreateCmd(), workspaceEditCmd(), useWorkspaceCmd(), workspaceLeaveCmd(), workspaceDeleteCmd(),
		memberCmd(), projectCmd(), folderCmd(), auditCmd(false))
	return cmd
}

// at turns the client to one of the login's workspaces, by name or id (""
// keeps the one in use), so what it announces names that one. inUse tells
// whether it was in use already.
func (c *Client) at(ctx context.Context, name string) (w workspace, inUse bool, err error) {
	list, err := c.workspaces(ctx)
	if err != nil {
		return w, false, err
	}
	if name == "" && c.Workspace == "" {
		if err := c.onlyWorkspace(ctx); err != nil {
			return w, false, err
		}
	}
	name = cmp.Or(name, c.Workspace)
	w, ok := pick(list, name)
	if !ok {
		return w, false, fmt.Errorf("no workspace named %q in %s (yours: %s)", name, c.Context, wsNames(list))
	}
	inUse = w.ID == c.Workspace
	c.Workspace, c.WorkspaceName = w.ID, w.Name
	return w, inUse, nil
}

// wholeWorkspace is a workspace with what it holds.
type wholeWorkspace struct {
	domain.WorkspaceWithRole
	Contents domain.WorkspaceContents `json:"contents"`
}

func (c *Client) wholeWorkspace(ctx context.Context) (wholeWorkspace, error) {
	var w wholeWorkspace
	err := c.Do(ctx, "GET", c.ws(""), nil, &w)
	return w, err
}

// holds says in a line what is in a workspace.
func holds(c domain.WorkspaceContents) string {
	var parts []string
	add := func(n int, one, many, more string) {
		if n > 0 {
			parts = append(parts, plural(n, one, many)+more)
		}
	}
	on := ""
	if c.Active > 0 {
		on = fmt.Sprintf(" (%d on)", c.Active)
	}
	add(c.Workflows, "workflow", "workflows", on)
	add(c.Tables, "table", "tables", " ("+plural(int(c.Rows), "row", "rows")+")")
	add(c.Apps, "app", "apps", "")
	add(c.Connections, "connection", "connections", "")
	add(c.Providers, "AI provider", "AI providers", "")
	add(c.Rooms, "room", "rooms", "")
	add(c.Pictures, "picture", "pictures", "")
	return cmp.Or(strings.Join(parts, ", "), "nothing yet")
}

func workspaceShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "show [NAME]",
		Short: "Show what a workspace holds and your role in it (default: the one in use)",
		Example: `  capiflow workspace show
  capiflow workspace show Marketing -o json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			if _, _, err := c.at(cmd.Context(), strings.Join(args, "")); err != nil {
				return err
			}
			whole, err := c.wholeWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, whole, nil)
			}
			fmt.Printf("Workspace: %s (%s)\n", whole.Name, whole.ID)
			fmt.Printf("Your role: %s\n", whole.Role)
			fmt.Printf("Members:   %d\n", whole.Contents.Members)
			fmt.Printf("Projects:  %d\n", whole.Contents.Projects)
			fmt.Printf("Holds:     %s\n", holds(whole.Contents))
			if n := whole.Contents.Manifests; n > 0 {
				fmt.Printf("Kept by:   %s of the server's manifests folder\n", plural(n, "file", "files"))
			}
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func workspaceCreateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "create NAME",
		Short:   "Create a workspace (you own it)",
		Example: `  capiflow workspace create Marketing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var w workspace
			if err := c.Do(cmd.Context(), "POST", "/workspaces", map[string]any{"name": args[0]}, &w); err != nil {
				return err
			}
			fmt.Printf("Created workspace %q (%s). Switch to it with: capiflow use %s\n", w.Name, w.ID, quoted(w.Name))
			return nil
		},
	}
}

func workspaceEditCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:   "edit NAME",
		Short: "Rename a workspace you own",
		Long: `Gives a workspace another name; everything in it stays as it is. Logins of other
computers go on working. Files of the server's manifests folder find a
workspace by its name: rename its folder there too.`,
		Example: `  capiflow workspace edit Marketing --name "Marketing and sales"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return errors.New("nothing to change: use --name")
			}
			c, err := connectServer()
			if err != nil {
				return err
			}
			w, _, err := c.at(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			was := w.Name
			if err := c.Do(cmd.Context(), "PATCH", c.ws(""), map[string]any{"name": name}, &w); err != nil {
				return err
			}
			fmt.Printf("The workspace %s is now called %s.\n", was, w.Name)
			return rememberWorkspace(w.ID, w)
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "the new name")
	return cmd
}

func workspaceLeaveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "leave NAME",
		Short: "Leave a workspace somebody else owns",
		Long: `Takes you out of a workspace; what you made in it stays. To come back, its
owner or an admin has to add you again. The owner passes the workspace on first
(capiflow workspace member edit EMAIL --role owner), or deletes it.`,
		Example: `  capiflow workspace leave Marketing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			w, inUse, err := c.at(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirm(yes, fmt.Sprintf("You will no longer see the workspace %s. Leave it?", w.Name)); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", c.ws("/leave"), nil, nil); err != nil {
				return err
			}
			fmt.Printf("You left the workspace %s.\n", w.Name)
			return c.gone(cmd.Context(), w, inUse)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}

func workspaceDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a workspace you own, with everything in it",
		Long: `Deletes a workspace for good: its workflows and what they ran, tables, apps,
connections, AI providers, rooms, pictures, and its members' places in it. It says
what the workspace holds and asks for its name. While something runs in it, the
command says what to do first, and deletes nothing. Backups made before still
have it.`,
		Example: `  capiflow workspace delete Marketing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			w, inUse, err := c.at(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			whole, err := c.wholeWorkspace(cmd.Context())
			if err != nil {
				return err
			}
			if whole.Contents.InUse() != "" {
				return &domain.WorkspaceInUse{Contents: whole.Contents}
			}
			fmt.Fprintf(stderr, "The workspace %s holds: %s. Members: %d.\n", w.Name, holds(whole.Contents), whole.Contents.Members)
			if err := confirmDelete(yes, "the workspace", w.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws("?name="+url.QueryEscape(w.Name)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted the workspace %s.\n", w.Name)
			return c.gone(cmd.Context(), w, inUse)
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}

// gone forgets a workspace this login no longer has, in the saved logins too,
// and says how to go on when it was the one in use.
func (c *Client) gone(ctx context.Context, w workspace, inUse bool) error {
	if err := rememberWorkspace(w.ID, workspace{}); err != nil || !inUse {
		return err
	}
	list, err := c.workspaces(ctx)
	if err != nil || len(list) == 0 {
		fmt.Println("You are in no workspace now. Create one with: capiflow workspace create NAME")
		return nil
	}
	fmt.Printf("It was the one in use. Choose another with: capiflow use %s (yours: %s)\n", quoted(list[0].Name), wsNames(list))
	return nil
}

// rememberWorkspace puts a workspace's new name in the saved logins that are
// in it, or takes it out of them when now is empty.
func rememberWorkspace(id string, now workspace) error {
	f, _, err := readCtlFile()
	if err != nil {
		return err
	}
	changed := false
	for i := range f.Contexts {
		if f.Contexts[i].Workspace == id {
			f.Contexts[i].Workspace, f.Contexts[i].WorkspaceName, changed = now.ID, now.Name, true
		}
	}
	if f.Local != nil && f.Local.Workspace == id {
		f.Local, changed = &localChoice{Workspace: now.ID, WorkspaceName: now.Name}, true
		if now.ID == "" {
			f.Local = nil
		}
	}
	if !changed {
		return nil
	}
	_, err = writeCtlFile(f)
	return err
}
