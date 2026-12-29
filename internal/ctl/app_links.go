package ctl

import (
	"cmp"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// appLinkCmd manages the personal links of a restricted app.
func appLinkCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "link APP",
		Aliases: []string{"links"},
		Short:   "Personal links to a restricted app: list, create and take them back",
		Long: `A restricted app opens for the members of the workspace and for whoever holds one of
its personal links. Each person gets their own, with no account or password, and one
can be taken back without touching the others. A link is printed once, when it is
made. It leads to the app's own address when it has one.`,
		Example: `  capiflow app link orders
  capiflow app link create orders --for Ana
  capiflow app link delete orders 01a2...`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			a, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var list []domain.AppLink
			if err := c.Do(cmd.Context(), "GET", c.ws(appPath(a.ID)+"/links"), nil, &list); err != nil {
				return err
			}
			if len(list) == 0 && !forPrograms(output) {
				fmt.Printf("%q has no personal link. Make one with: capiflow app link create %s --for NAME\n", a.Name, quoted(a.Slug))
				return nil
			}
			return render(output, list, func(t *table) {
				t.head("ID", "FOR", "LAST OPENED", "CREATED")
				for _, l := range list {
					used := "never"
					if l.LastUsedAt != nil {
						used = ago(*l.LastUsedAt)
					}
					t.row(l.ID, l.Label, used, ago(l.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(appLinkCreateCmd(), appLinkDeleteCmd())
	return cmd
}

func appLinkCreateCmd() *cobra.Command {
	var who string
	cmd := &cobra.Command{
		Use:     "create APP --for NAME",
		Short:   "Make a personal link for one person (it is printed once)",
		Example: `  capiflow app link create orders --for Ana`,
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
			var out struct {
				Link domain.AppLink `json:"link"`
				Path string         `json:"path"`
				URL  string         `json:"url"` // at the app's own address
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(appPath(a.ID)+"/links"), map[string]any{"label": who}, &out); err != nil {
				return err
			}
			fmt.Printf("Link for %s (not shown again):\n%s\n", out.Link.Label, cmp.Or(out.URL, strings.TrimRight(c.Server, "/")+out.Path))
			if a.Access != domain.AppRestricted {
				fmt.Fprintf(stderr, "Note: %q is %s, and a link opens only a restricted app: capiflow app access %s restricted\n", a.Name, a.Access, quoted(a.Slug))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&who, "for", "", "who the link is for (a note of yours)")
	_ = cmd.MarkFlagRequired("for")
	return cmd
}

func appLinkDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete APP ID",
		Short:   "Take a personal link back: that person stops seeing the app",
		Example: `  capiflow app link delete orders 01a2...`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			a, err := c.app(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(appPath(a.ID)+"/links/"+url.PathEscape(args[1])), nil, nil); err != nil {
				return err
			}
			fmt.Println("Link taken back.")
			return nil
		},
	}
}
