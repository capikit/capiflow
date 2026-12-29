package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// member finds a member by id, e-mail or name.
func (c *Client) member(ctx context.Context, ref string) (domain.Member, error) {
	var ms []domain.Member
	if err := c.Do(ctx, "GET", c.ws("/members"), nil, &ms); err != nil {
		return domain.Member{}, err
	}
	for _, m := range ms {
		if m.UserID == ref || (m.User != nil && (strings.EqualFold(m.User.Email, ref) || strings.EqualFold(m.User.Name, ref))) {
			return m, nil
		}
	}
	return domain.Member{}, fmt.Errorf("no member %q (capiflow workspace member lists them)", ref)
}

func memberCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "member",
		Aliases: []string{"members"},
		Short:   "The workspace's members and their roles; add them, change their role, remove them",
		Long: `Lists the members of the workspace. A role says what each may do. A viewer reads. An
editor also works on workflows, tables, apps and rooms, and adds connections. An
admin also changes and deletes connections, and manages the members. The owner,
only one, also manages the AI providers and the workspace itself, and passes it on
to an admin by giving them that role.

The account must exist first: an administrator of the server creates it, or
invites the person, in the panel or with capiflow local user on the server.`,
		Example: `  capiflow workspace member
  capiflow workspace member add ana@example.com --role editor
  capiflow workspace member edit ana@example.com --role viewer
  capiflow workspace member edit ana@example.com --role owner   # pass the workspace on to an admin
  capiflow workspace member delete ana@example.com`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var ms []domain.Member
			if err := c.Do(cmd.Context(), "GET", c.ws("/members"), nil, &ms); err != nil {
				return err
			}
			return render(output, ms, func(t *table) {
				t.head("EMAIL", "NAME", "ROLE", "SINCE")
				for _, m := range ms {
					email, name := m.UserID, "-"
					if m.User != nil {
						email, name = m.User.Email, m.User.Name
					}
					t.row(email, name, string(m.Role), ago(m.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	var role string
	add := &cobra.Command{
		Use:     "add EMAIL",
		Short:   "Add an existing account to the workspace",
		Example: `  capiflow workspace member add ana@example.com --role editor`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", c.ws("/members"), map[string]any{"email": args[0], "role": role}, nil); err != nil {
				return err
			}
			fmt.Printf("Added %s as %s.\n", args[0], role)
			return nil
		},
	}
	add.Flags().StringVar(&role, "role", "editor", "admin, editor or viewer")
	var newRole string
	var passOn bool
	setRole := &cobra.Command{
		Use:   "edit MEMBER",
		Short: "Change a member's role (admin, editor or viewer), or pass the workspace on to them (owner)",
		Long: `Changes a member's role. With --role owner, the owner passes the workspace on to
one of its admins, and stays in it as an admin: only the new owner can undo it.`,
		Example: `  capiflow workspace member edit ana@example.com --role viewer
  capiflow workspace member edit ana@example.com --role owner`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if newRole == "" {
				return errors.New("nothing to change: use --role admin, editor, viewer or owner")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			m, err := c.member(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if newRole == string(domain.RoleOwner) {
				if err := confirm(passOn, fmt.Sprintf("%s becomes the owner of the workspace %s, and you an admin of it. Go on?", args[0], c.workspaceName())); err != nil {
					return err
				}
				if err := c.Do(cmd.Context(), "POST", c.ws("/owner"), map[string]any{"userId": m.UserID}, nil); err != nil {
					return err
				}
				fmt.Printf("%s now owns the workspace %s; you are an admin of it.\n", args[0], c.workspaceName())
				return nil
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws("/members/"+url.PathEscape(m.UserID)), map[string]any{"role": newRole}, nil); err != nil {
				return err
			}
			fmt.Printf("%s is now %s.\n", args[0], newRole)
			return nil
		},
	}
	setRole.Flags().StringVar(&newRole, "role", "", "admin, editor or viewer; owner passes the workspace on")
	setRole.Flags().BoolVar(&passOn, "yes", false, "do not ask before passing the workspace on")
	var yes bool
	remove := &cobra.Command{
		Use:     "delete MEMBER",
		Aliases: []string{"remove"},
		Short:   "Remove a member from the workspace (the account stays)",
		Example: `  capiflow workspace member delete ana@example.com --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			m, err := c.member(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "member", args[0]); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws("/members/"+url.PathEscape(m.UserID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Removed %s from the workspace.\n", args[0])
			return nil
		},
	}
	remove.Flags().BoolVar(&yes, "yes", false, "do not ask")
	cmd.AddCommand(add, setRole, remove)
	return cmd
}
