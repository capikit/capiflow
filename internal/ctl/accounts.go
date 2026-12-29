package ctl

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

func keyCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "key",
		Aliases: []string{"keys", "api-keys"},
		Short:   "List your API keys (create and revoke them in the panel)",
		Long: `Lists the API keys of the account this login acts as. Only the start of each is
shown: the server does not keep the rest. An API key cannot create or revoke
keys, so one that leaks cannot make more: that takes a person signed in to the
panel (Settings > My account > API keys).`,
		Example: `  capiflow key`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var ks []struct {
				ID         string     `json:"id"`
				Name       string     `json:"name"`
				Prefix     string     `json:"prefix"`
				Scopes     []string   `json:"scopes"`
				ReadOnly   bool       `json:"readOnly"`
				LastUsedAt *time.Time `json:"lastUsedAt"`
				CreatedAt  time.Time  `json:"createdAt"`
			}
			if err := c.Do(cmd.Context(), "GET", "/api-keys", nil, &ks); err != nil {
				return err
			}
			return render(output, ks, func(t *table) {
				t.head("NAME", "STARTS WITH", "FOR", "READ ONLY", "LAST USED", "CREATED")
				for _, k := range ks {
					last := "never"
					if k.LastUsedAt != nil {
						last = ago(*k.LastUsedAt)
					}
					t.row(k.Name, k.Prefix+"…", strings.Join(k.Scopes, ","), yesNo(k.ReadOnly), last, ago(k.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func userCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "user",
		Aliases: []string{"users"},
		Short:   "The server's accounts: list, show, disable, sign out (administrators of the server)",
		Long: `Manages the accounts of the server; only administrators of the server may.

Creating an account, giving it a new password and making it an administrator
are left to a person: in the panel (Settings > Server > Users), or on the server
itself with "capiflow local user". Belonging to a workspace is "capiflow workspace
member".`,
		Example: `  capiflow admin user
  capiflow admin user show ana@example.com
  capiflow admin user disable ana@example.com
  capiflow admin user signout ana@example.com
  capiflow admin user edit ana@example.com --name Ana`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var us []domain.User
			if err := c.Do(cmd.Context(), "GET", "/users", nil, &us); err != nil {
				return err
			}
			return render(output, us, func(t *table) {
				t.head("EMAIL", "NAME", "ADMIN", "STATE", "LAST SIGN-IN", "CREATED")
				for _, u := range us {
					t.row(u.Email, u.Name, yesNo(u.IsAdmin), accountState(u), agoPtr(u.LastLoginAt), ago(u.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)

	var showOut string
	show := &cobra.Command{
		Use:     "show EMAIL",
		Short:   "An account and the workspaces it belongs to",
		Example: `  capiflow admin user show ana@example.com`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var out struct {
				User       domain.User                `json:"user"`
				Workspaces []domain.WorkspaceWithRole `json:"workspaces"`
			}
			if err := c.Do(cmd.Context(), "GET", "/users/"+url.PathEscape(args[0]), nil, &out); err != nil {
				return err
			}
			if showOut != "" && showOut != "table" {
				return render(showOut, out, nil)
			}
			u := out.User
			fmt.Printf("%s <%s>\n", u.Name, u.Email)
			fmt.Printf("  administrator: %s\n  state:         %s\n  last sign-in:  %s\n  created:       %s\n",
				yesNo(u.IsAdmin), accountState(u), agoPtr(u.LastLoginAt), ago(u.CreatedAt))
			fmt.Println("  workspaces:")
			for _, w := range out.Workspaces {
				fmt.Printf("    %s (%s)\n", w.Name, w.Role)
			}
			return nil
		},
	}
	outputFlag(show, &showOut)

	patch := func(use, short, done string, body map[string]any) *cobra.Command {
		return &cobra.Command{
			Use: use + " EMAIL", Short: short, Example: "  capiflow admin user " + use + " ana@example.com", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				c, err := connectServer()
				if err != nil {
					return err
				}
				if err := c.Do(cmd.Context(), "PATCH", "/users/"+url.PathEscape(args[0]), body, nil); err != nil {
					return err
				}
				fmt.Printf(done+"\n", args[0])
				return nil
			},
		}
	}
	disable := patch("disable", "Switch an account off: it cannot sign in, and its sessions and API keys stop working",
		"%s is disabled.", map[string]any{"disabled": true})
	enable := patch("enable", "Switch a disabled account back on", "%s can sign in again.", map[string]any{"disabled": false})

	signout := &cobra.Command{
		Use:     "signout EMAIL",
		Short:   "End every session of an account and revoke its API keys",
		Example: `  capiflow admin user signout ana@example.com`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", "/users/"+url.PathEscape(args[0])+"/signout", map[string]any{}, nil); err != nil {
				return err
			}
			fmt.Printf("%s was signed out everywhere.\n", args[0])
			return nil
		},
	}

	var name, email string
	edit := &cobra.Command{
		Use:     "edit EMAIL",
		Short:   "Change an account's name or e-mail",
		Example: `  capiflow admin user edit ana@example.com --name Ana --email office@example.com`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if cmd.Flags().Changed("name") {
				body["name"] = name
			}
			if cmd.Flags().Changed("email") {
				body["email"] = email
			}
			if len(body) == 0 {
				return errors.New("nothing to change: use --name or --email")
			}
			c, err := connectServer()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "PATCH", "/users/"+url.PathEscape(args[0]), body, nil); err != nil {
				return err
			}
			fmt.Printf("Updated %s.\n", args[0])
			return nil
		},
	}
	edit.Flags().StringVar(&name, "name", "", "new name")
	edit.Flags().StringVar(&email, "email", "", "new e-mail")

	cmd.AddCommand(show, edit, disable, enable, signout)
	return cmd
}

func accountState(u domain.User) string {
	if u.Disabled() {
		return "disabled"
	}
	return "active"
}
