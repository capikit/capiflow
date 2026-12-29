package ctl

import (
	"fmt"
	"net/url"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

func inviteCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "invite",
		Aliases: []string{"invites"},
		Short:   "The invites: links that let one person create an account, once; list and cancel them",
		Long: `An invite is a link that lets one person create their own account, with a
workspace of their own. No e-mail is sent: the administrator hands the link
over. Making one needs a person: in the panel (Settings), or on the server
with "capiflow local user invite".`,
		Example: `  capiflow admin invite
  capiflow admin invite delete 01a2...`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var list []domain.Invite
			if err := c.Do(cmd.Context(), "GET", "/invites", nil, &list); err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("ID", "FOR", "STATE", "CREATED")
				for _, i := range list {
					state := "open until " + i.ExpiresAt.Local().Format("2006-01-02")
					switch {
					case i.UsedAt != nil:
						state = "used by " + i.UsedBy
					case !i.Open(time.Now()):
						state = "expired"
					}
					t.row(i.ID, i.Label, state, ago(i.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(&cobra.Command{
		Use:     "delete ID",
		Aliases: []string{"remove", "cancel"},
		Short:   "Cancel an invite: its link stops working",
		Example: `  capiflow admin invite delete 01a2...`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/invites/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Println("Invite cancelled.")
			return nil
		},
	})
	return cmd
}
