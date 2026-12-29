package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// app is an app as the server answers it. URL is all of the address of its own,
// for one that has it and opens there; a list of apps does not say it.
type app struct {
	domain.App
	URL string `json:"url,omitempty"`
}

// opensAt is where people open it: at its own address when it has one, else at
// its page of the server.
func (c *Client) opensAt(a app) string {
	switch {
	case a.URL != "":
		return a.URL
	case a.Domain != "":
		return a.Domain
	case c.Server == inProcess: // whoever reads it is on the server already
		return "/apps/" + a.ID
	}
	return c.Server + "/apps/" + a.ID
}

func appPath(id string) string { return "/apps/" + id }

// app finds one by its slug, its name or its id.
func (c *Client) app(ctx context.Context, ref string) (app, error) {
	var list []app
	if err := c.Do(ctx, "GET", c.ws("/apps"), nil, &list); err != nil {
		return app{}, err
	}
	for _, a := range list { // the slug is unique, a name may not be
		if a.Slug == ref {
			return a, nil
		}
	}
	return named(list, ref, kindOfThing{"app", "apps", "capiflow app"},
		func(a app) (string, []string) { return a.ID, []string{a.Name} })
}

func appCmd() *cobra.Command {
	var output, projectName string
	cmd := &cobra.Command{
		Use:     "app",
		Aliases: []string{"apps"},
		Short:   "Apps: list them, who can open each and at which address, its versions and its pictures",
		Long: `Lists the apps. An app is made of pages of blocks (numbers, charts, tables, forms,
buttons) that show the workspace's tables and run its workflows. It is found by its
slug (the short name), its name or its id.

Its pages are written in a file: capiflow app export SLUG prints it, capiflow apply
-f FILE creates or changes the app (see capiflow explain app). It opens at /apps/ID of
the server, and at an address of its own once it has one: capiflow app address.`,
		Example: `  capiflow app
  capiflow app show prices
  capiflow app export prices > prices.yaml
  capiflow app access prices public
  capiflow app address prices shop.example.com
  capiflow app link create prices --for Ana
  capiflow app versions prices`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var list []app
			if err := c.Do(cmd.Context(), "GET", c.ws("/apps"+projectQuery(projectName)), nil, &list); err != nil {
				return err
			}
			projectOf := func(string) string { return "-" }
			if !forPrograms(output) && len(list) > 0 {
				if projectOf, err = c.projectNames(cmd.Context()); err != nil {
					return err
				}
			}
			return render(output, list, func(t *table) {
				t.head("SLUG", "NAME", "PROJECT", "OPEN TO", "PAGES", "CHANGED", "ADDRESS")
				for _, a := range list {
					t.row(a.Slug, a.Name, projectOf(a.ProjectID), a.Access, strconv.Itoa(len(a.Pages)), ago(a.UpdatedAt), c.opensAt(a))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	projectFlag(cmd, &projectName, "apps")
	cmd.AddCommand(appShowCmd(), appMoveCmd(), appAccessCmd(), appAddressCmd(), appLinkCmd(), appVersionsCmd(), appRestoreCmd(),
		exportOf("app"), mediaCmd(), appDeleteCmd())
	return cmd
}

// accessSays says who may open an app.
var accessSays = map[string]string{
	domain.AppInternal:   "the members of the workspace, signed in",
	domain.AppRestricted: "the members of the workspace, and who has a personal link",
	domain.AppPublic:     "anyone who has the address",
}

func appShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "show APP",
		Short: "Show an app: where it opens, who may open it and its pages",
		Example: `  capiflow app show prices
  capiflow app show prices -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if forPrograms(output) {
				var raw any
				if err := c.Do(cmd.Context(), "GET", c.ws(appPath(found.ID)), nil, &raw); err != nil {
					return err
				}
				return render(output, raw, nil)
			}
			var a app
			if err := c.Do(cmd.Context(), "GET", c.ws(appPath(found.ID)), nil, &a); err != nil {
				return err
			}
			projectOf, err := c.projectNames(cmd.Context())
			if err != nil {
				return err
			}
			t := newTable()
			t.row("Name:", a.Name)
			t.row("Slug:", a.Slug)
			t.row("Id:", a.ID)
			t.row("Project:", projectOf(a.ProjectID))
			if a.Description != "" {
				t.row("Description:", a.Description)
			}
			if own := a.Domain; own != "" && a.URL == "" {
				t.row("Address:", own+", where it does not open yet (capiflow app address "+quoted(a.Slug)+" says why)")
				a.Domain = ""
			}
			t.row("Opens at:", c.opensAt(a))
			t.row("Open to:", strings.TrimSuffix(a.Access+": "+accessSays[a.Access], ": "))
			t.row("Changed:", ago(a.UpdatedAt))
			t.flush()
			fmt.Println("\nPages:")
			t = newTable()
			for _, p := range a.Pages {
				t.row("  "+p.Title, "/"+p.Path, plural(len(p.AllBlocks()), "block", "blocks"))
			}
			t.flush()
			fmt.Printf("\nAs a file: capiflow app export %s\n", quoted(a.Slug))
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func appMoveCmd() *cobra.Command {
	var projectName string
	var none bool
	cmd := &cobra.Command{
		Use:   "move APP (--project PROJECT | --no-project)",
		Short: "Move an app to another project, or out of any project",
		Long: `Moves an app to another project of the workspace. Its slug, its address and who can
open it stay as they are.`,
		Example: `  capiflow app move prices --project Finance
  capiflow app move prices --no-project`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if none == (projectName != "") {
				return errors.New("say where: --project NAME, or --no-project")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			a, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var to project
			if !none {
				if to, err = c.project(cmd.Context(), projectName); err != nil {
					return err
				}
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(appPath(a.ID)+"/move"), map[string]any{"projectId": to.ID}, nil); err != nil {
				return err
			}
			if none {
				fmt.Printf("The app %q is in no project now.\n", a.Name)
				return nil
			}
			fmt.Printf("The app %q is in the project %s now.\n", a.Name, to.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "the project to move it to")
	cmd.Flags().BoolVar(&none, "no-project", false, "out of any project")
	return cmd
}

func appAccessCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "access APP internal|restricted|public",
		Short: "Change who can open an app",
		Long: `internal: ` + accessSays[domain.AppInternal] + `.
restricted: ` + accessSays[domain.AppRestricted] + ` (capiflow app link).
public: ` + accessSays[domain.AppPublic] + `.`,
		Example: `  capiflow app access prices restricted
  capiflow app access prices public`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if accessSays[args[1]] == "" {
				return fmt.Errorf("an app is internal, restricted or public, not %q", args[1])
			}
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			// As it came: a field this command does not know goes back too.
			var whole map[string]any
			if err := c.Do(cmd.Context(), "GET", c.ws(appPath(found.ID)), nil, &whole); err != nil {
				return err
			}
			whole["access"] = args[1]
			if err := c.Do(cmd.Context(), "PUT", c.ws(appPath(found.ID)), whole, nil); err != nil {
				return err
			}
			fmt.Printf("The app %q is now %s: it opens to %s.\n", found.Name, args[1], accessSays[args[1]])
			return nil
		},
	}
}

// address is the address of its own of an app, and how it is.
type address struct {
	Domain  string `json:"domain"`
	URL     string `json:"url"`
	State   string `json:"state"` // ok, waiting, error or off
	Message string `json:"message,omitempty"`
	// HTTPS is who does it: own (the server), capibox (the one it runs on) or
	// proxy (what is in front of the server).
	HTTPS string `json:"https"`
}

func (a address) print(c *Client, of app) {
	if a.Domain == "" {
		fmt.Printf("%q has no address of its own: it opens at %s/apps/%s\n", of.Name, c.Server, of.ID)
		fmt.Printf("Give it one with: capiflow app address %s shop.example.com\n", quoted(of.Slug))
		return
	}
	state := map[string]string{"ok": "it works", "waiting": "it does not open yet", "error": "it does not work", "off": "this server does not answer at addresses of apps"}[a.State]
	t := newTable()
	t.row("Address:", cmp.Or(a.URL, a.Domain))
	t.row("State:", dash(cmp.Or(state, a.State)))
	t.flush()
	if a.Message != "" {
		fmt.Println(a.Message)
	}
}

func appAddressCmd() *cobra.Command {
	var output string
	var none bool
	cmd := &cobra.Command{
		Use:   "address APP [HOST | --none]",
		Short: "Show or set the address of its own that an app opens at",
		Long: `An app opens at /apps/ID of the server. With an address of its own it also opens at
a name like shop.example.com, which only one app of the server can have. The name has
to lead to this server: make an A or AAAA record for it in its DNS. The command says
whether the app opens there and, when it does not yet, what is missing.`,
		Example: `  capiflow app address prices
  capiflow app address prices shop.example.com
  capiflow app address prices --none`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if none && len(args) == 2 {
				return errors.New("give the address or --none, not both")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			a, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			method, change := "GET", any(nil)
			switch {
			case none:
				method, change = "PUT", map[string]any{"domain": ""}
			case len(args) == 2:
				method, change = "PUT", map[string]any{"domain": args[1]}
			}
			var is address
			if err := c.Do(cmd.Context(), method, c.ws(appPath(a.ID)+"/address"), change, &is); err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, is, nil)
			}
			is.print(c, a)
			return nil
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().BoolVar(&none, "none", false, "take its address away: it opens at /apps/ID only")
	return cmd
}

func appDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete APP",
		Short:   "Delete an app and its versions (its tables and workflows stay)",
		Example: `  capiflow app delete prices --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			a, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "the app", a.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(appPath(a.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted app %q.\n", a.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
