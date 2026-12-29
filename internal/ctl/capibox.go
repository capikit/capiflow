package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// serverCapibox is the capibox of the whole server: GET /capibox.
type serverCapibox struct {
	URL       string `json:"url"`
	Workspace string `json:"workspace,omitempty"`
	// Container is the one of that capibox in which this capiflow runs, ""
	// when it runs elsewhere.
	Container string `json:"container,omitempty"`
	HasKey    bool   `json:"hasKey"`
	// From is "panel" (also this command) or "config" (the server's own
	// settings, and then it is changed there); "" when there is none.
	From    string `json:"from,omitempty"`
	State   string `json:"state,omitempty"` // ok, error or off
	Version string `json:"version,omitempty"`
	Message string `json:"message,omitempty"`
	// Code is where the code that steps have in languages other than
	// JavaScript runs now: "capibox", "docker" or "" for nowhere.
	Code string `json:"code"`
}

func (c *Client) serverCapibox(ctx context.Context) (serverCapibox, error) {
	var box serverCapibox
	return box, c.Do(ctx, "GET", "/capibox", nil, &box)
}

func (b serverCapibox) print() {
	t := newTable()
	switch {
	case b.URL == "" && b.Message != "": // the link that is kept cannot be read
		t.row("Capibox:", b.Message)
	case b.URL == "":
		t.row("Capibox:", "none (link one: capiflow admin capibox set URL)")
	default:
		t.row("Address:", b.URL)
		t.row("Workspace:", cmp.Or(b.Workspace, "the only one its key opens"))
		t.row("API key:", map[bool]string{true: "saved", false: "none"}[b.HasKey])
		if b.Container != "" {
			t.row("This capiflow:", "runs there, in the container "+b.Container)
		}
		if b.From == "config" {
			t.row("Set in:", "the server's own settings (CAPIFLOW_CAPIBOX_*, or its configuration file)")
		}
		t.row("State:", b.stateText())
	}
	t.row("Code in other languages:", map[string]string{"capibox": "runs on the capibox", "docker": "runs on Docker",
		"": "does not run here: only JavaScript does"}[b.Code])
	t.flush()
}

// stateText says whether it answers.
func (b serverCapibox) stateText() string {
	text, known := map[string]string{"ok": "it works", "error": "it does not work"}[b.State]
	if !known {
		text = dash(b.State)
	}
	if b.Version != "" {
		text += " (capibox " + b.Version + ")"
	}
	if b.Message != "" {
		text += ": " + b.Message
	}
	return text
}

// capiboxCmd is `capiflow admin capibox`.
func capiboxCmd() *cobra.Command {
	show := func(output *string) func(*cobra.Command, []string) error {
		return func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			box, err := c.serverCapibox(cmd.Context())
			if err != nil {
				return err
			}
			if forPrograms(*output) {
				return render(*output, box, nil)
			}
			box.print()
			return nil
		}
	}
	var output, output2 string
	cmd := &cobra.Command{
		Use:   "capibox",
		Short: "The capibox of the whole server, which runs containers for it: show, set, test, remove",
		Long: `capibox is the sister program that runs containers. This is the one the whole server
is linked to. It runs the code that steps have in languages other than JavaScript,
for the workspaces with no capibox of their own, and the addresses of the apps can
lead through it. It takes its address and an API key made in its panel (Settings > My
account > API keys).

For the steps that build and run containers, a workspace has a connection of its own:
capiflow connection create NAME --type capibox.`,
		Example: `  capiflow admin capibox
  capiflow admin capibox set https://box.example.com:7171
  capiflow admin capibox test
  capiflow admin capibox remove`,
		Args: cobra.NoArgs,
		RunE: show(&output),
	}
	outputFlag(cmd, &output)
	again := &cobra.Command{
		Use:     "show",
		Short:   "Show it (the same as capiflow admin capibox alone)",
		Example: `  capiflow admin capibox show -o json`,
		Args:    cobra.NoArgs,
		RunE:    show(&output2),
	}
	outputFlag(again, &output2)
	cmd.AddCommand(again, capiboxSetCmd(), capiboxTestCmd(), capiboxRemoveCmd())
	return cmd
}

func capiboxSetCmd() *cobra.Command {
	var workspace, container string
	var key providerKey
	cmd := &cobra.Command{
		Use:   "set [URL]",
		Short: "Link the server to a capibox, or change how it is linked",
		Long: `Links the server to a capibox. For a new address it asks for the API key, without
showing what is typed: the server never sends a key it has to another address. In a
script, --key-stdin reads the key from standard input.

What is left out stays as it is. The server tries the capibox first, and keeps only a
link that works.`,
		Example: `  capiflow admin capibox set https://box.example.com:7171
  capiflow admin capibox set https://box.example.com:7171 --key-stdin < box.key
  capiflow admin capibox set --capibox-workspace Shop
  capiflow admin capibox set --ask-key`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			if len(args) == 1 {
				body["url"] = strings.TrimSpace(args[0])
			}
			if cmd.Flags().Changed("capibox-workspace") {
				body["workspace"] = workspace
			}
			if cmd.Flags().Changed("container") {
				body["container"] = container
			}
			if len(body) == 0 && !key.ask && !key.piped {
				return errors.New("nothing to change: give the address, --capibox-workspace, --container, --ask-key or --key-stdin")
			}
			c, err := connectServer()
			if err != nil {
				return err
			}
			before, err := c.serverCapibox(cmd.Context())
			if err != nil {
				return err
			}
			switch {
			case len(args) == 1:
				key.ask = key.ask || !key.piped && !sameServer(before.URL, args[0])
			case before.URL == "":
				return errors.New("this server is linked to no capibox yet: say which, capiflow admin capibox set URL")
			}
			if err := key.into(c, body); err != nil {
				return err
			}
			var now serverCapibox
			if err := c.Do(cmd.Context(), "PUT", "/capibox", body, &now); err != nil {
				return err
			}
			now.print()
			return nil
		},
	}
	// --workspace is the one of capiflow, in every command.
	cmd.Flags().StringVar(&workspace, "capibox-workspace", "", `the workspace of the capibox to work in, by its name ("" for the only one its key opens)`)
	cmd.Flags().StringVar(&container, "container", "", `the container of the capibox in which this capiflow runs ("" when it runs elsewhere)`)
	key.flags(cmd)
	return cmd
}

func capiboxTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "test",
		Short:   "Try it: the server signs in to the capibox and leaves",
		Example: `  capiflow admin capibox test`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			box, err := c.serverCapibox(cmd.Context())
			if err != nil {
				return err
			}
			if box.URL == "" {
				return errors.New("this server is linked to no capibox: capiflow admin capibox set URL")
			}
			var is struct {
				Version   string `json:"version"`
				Workspace string `json:"workspace"`
			}
			if err := c.Do(cmd.Context(), "POST", "/capibox/test", nil, &is); err != nil {
				return fmt.Errorf("the capibox at %s does not work: %w", box.URL, err)
			}
			fmt.Printf("The capibox at %s works (version %s, workspace %s).\n", box.URL, dash(is.Version), dash(is.Workspace))
			return nil
		},
	}
}

func capiboxRemoveCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "remove",
		Aliases: []string{"delete", "rm"},
		Short:   "Take the link away (nothing changes in the capibox)",
		Long: `Takes the link to the capibox away from the server, with the key saved for it. Nothing
changes in the capibox. Code in other languages then runs on Docker, when the server
has it.`,
		Example: `  capiflow admin capibox remove --yes`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			box, err := c.serverCapibox(cmd.Context())
			if err != nil {
				return err
			}
			if box.URL == "" {
				fmt.Println("This server is linked to no capibox.")
				return nil
			}
			if err := confirm(yes, fmt.Sprintf("Take the link to the capibox at %s away from the server %s?", box.URL, c.Server)); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/capibox", nil, nil); err != nil {
				return err
			}
			fmt.Printf("The server is no longer linked to the capibox at %s.\n", box.URL)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
