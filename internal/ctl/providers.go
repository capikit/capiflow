package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

// provider is a service of AI models that the workspace uses.
type provider struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	DefaultModel string `json:"defaultModel"`
	// FromEnv: the server's environment has it, so it is not changed here.
	FromEnv bool   `json:"fromEnv"`
	BaseURL string `json:"baseUrl"`
	Access  string `json:"access"`
	// Installed is said of one that is a program of the server.
	Installed *bool `json:"installed,omitempty"`
}

func (c *Client) providers(ctx context.Context) ([]provider, error) {
	var list []provider
	return list, c.Do(ctx, "GET", c.ws("/providers"), nil, &list)
}

// provider finds one by its name or id.
func (c *Client) provider(ctx context.Context, ref string) (provider, error) {
	list, err := c.providers(ctx)
	if err != nil {
		return provider{}, err
	}
	return named(list, ref, kindOfThing{"AI provider", "AI providers", "capiflow provider"},
		func(p provider) (string, []string) { return p.ID, []string{p.Name} })
}

func providerPath(id string) string { return "/providers/" + url.PathEscape(id) }

// providerKind is a service capiflow can use, and what it needs.
type providerKind struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Access    string `json:"access"`
	Key       string `json:"key"` // required, optional or none
	BaseURL   string `json:"baseUrl"`
	ModelHint string `json:"modelHint"`
	Installed *bool  `json:"installed"`
	SignIn    string `json:"signIn,omitempty"`
}

func (c *Client) providerKinds(ctx context.Context) ([]providerKind, error) {
	var list []providerKind
	return list, c.Do(ctx, "GET", "/provider-kinds", nil, &list)
}

func providerCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "provider",
		Aliases: []string{"providers"},
		Short:   "AI providers of the assistant and the AI steps: list, create, edit and delete them, see their models",
		Long: `Lists the AI providers: the services, or the programs of the server, whose models the
assistant, the rooms and the AI steps use. An API key is kept encrypted on the server
and is never shown again. One set by the server's environment (FROM ENV) is changed
there.`,
		Example: `  capiflow provider
  capiflow provider kinds
  capiflow provider create Claude --kind anthropic --model claude-opus-5-5
  capiflow provider create Local --kind ollama --base-url http://192.0.2.10:11434
  capiflow provider models Claude
  capiflow provider edit Claude --ask-key
  capiflow provider delete Claude --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.providers(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "KIND", "MODEL", "ADDRESS", "FROM ENV")
				for _, p := range list {
					t.row(p.Name, p.Kind, dash(p.DefaultModel), dash(p.BaseURL), yesNo(p.FromEnv))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(providerKindsCmd(), providerModelsCmd(), providerCreateCmd(), providerEditCmd(), providerDeleteCmd())
	return cmd
}

func providerKindsCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "kinds",
		Aliases: []string{"kind"},
		Short:   "List the kinds of provider and what each needs",
		Example: `  capiflow provider kinds`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.providerKinds(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("KIND", "NAME", "API KEY", "ADDRESS", "A MODEL", "SIGN IN, ON THE SERVER")
				for _, k := range list {
					t.row(k.Kind, k.Name, k.Key, k.BaseURL, dash(k.ModelHint), dash(k.SignIn))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func providerModelsCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "models NAME",
		Aliases: []string{"model"},
		Short:   "List the models a provider offers, * on the one used when none is named",
		Example: `  capiflow provider models Claude`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.provider(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var out struct {
				Models  []string `json:"models"`
				Default string   `json:"default"`
			}
			if err := c.Do(cmd.Context(), "GET", c.ws(providerPath(p.ID)+"/models"), nil, &out); err != nil {
				return err
			}
			return render(output, out, func(t *table) {
				t.head("", "MODEL")
				for _, m := range out.Models {
					usual := ""
					if m == out.Default {
						usual = "*"
					}
					t.row(usual, m)
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// providerKey gets the API key of a provider without it being typed in the
// command, where the shell's history would keep it.
type providerKey struct{ ask, piped bool }

func (k *providerKey) flags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&k.ask, "ask-key", false, "ask for the API key, without showing what is typed")
	cmd.Flags().BoolVar(&k.piped, "key-stdin", false, "read the API key from standard input")
	cmd.MarkFlagsMutuallyExclusive("ask-key", "key-stdin")
}

// into puts the key in what is sent, when one was asked for or piped in.
func (k *providerKey) into(c *Client, body map[string]any) error {
	if !k.ask && !k.piped {
		return nil
	}
	c.announceTarget(true) // whoever types a key sees first which server it goes to
	read := func() (string, error) { return askSecret("API key", "--key-stdin < FILE reads it from a file") }
	if k.piped {
		read = func() (string, error) { return pipedSecret("API key") }
	}
	key, err := read()
	if err != nil {
		return err
	}
	body["apiKey"] = strings.TrimSpace(key)
	return nil
}

func providerCreateCmd() *cobra.Command {
	var kindName, baseURL, model string
	var key providerKey
	cmd := &cobra.Command{
		Use:   "create NAME --kind KIND",
		Short: "Create an AI provider and try it (capiflow provider kinds lists the kinds)",
		Long: `Creates an AI provider, and asks it for its models to see whether it answers. When its
kind needs an API key, the command asks for it without showing what is typed; in a
script, --key-stdin reads it from standard input.`,
		Example: `  capiflow provider create Claude --kind anthropic
  capiflow provider create Claude --kind anthropic --key-stdin < anthropic.key
  capiflow provider create Local --kind ollama --base-url http://192.0.2.10:11434 --model qwen3
  capiflow provider create Office --kind openai_compat --base-url https://ai.example.com/v1 --ask-key`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.providerKinds(cmd.Context())
			if err != nil {
				return err
			}
			kind, err := named(list, kindName, kindOfThing{"kind of provider", "kinds of provider", "capiflow provider kinds"},
				func(k providerKind) (string, []string) { return k.Kind, []string{k.Kind, k.Name} })
			if err != nil {
				return err
			}
			body := map[string]any{"kind": kind.Kind, "name": args[0], "baseUrl": baseURL, "defaultModel": model}
			key.ask = key.ask || kind.Key == "required" && !key.piped
			if err := key.into(c, body); err != nil {
				return err
			}
			var p provider
			if err := c.Do(cmd.Context(), "POST", c.ws("/providers"), body, &p); err != nil {
				return err
			}
			fmt.Printf("Created provider %q (%s).\n", p.Name, p.Kind)
			c.tryProvider(cmd.Context(), p.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&kindName, "kind", "", "the kind of provider")
	_ = cmd.MarkFlagRequired("kind")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "the address of the service, for a kind that has none of its own")
	cmd.Flags().StringVar(&model, "model", "", "the model to use when none is named")
	key.flags(cmd)
	return cmd
}

func providerEditCmd() *cobra.Command {
	var name, baseURL, model string
	var key providerKey
	cmd := &cobra.Command{
		Use:   "edit NAME",
		Short: "Change a provider's name, address, model or API key, and try it",
		Example: `  capiflow provider edit Claude --model claude-sonnet-5-5
  capiflow provider edit Claude --ask-key
  capiflow provider edit Claude --key-stdin < anthropic.key`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			said := cmd.Flags().Changed
			if !said("name") && !said("base-url") && !said("model") && !key.ask && !key.piped {
				return errors.New("nothing to change: use --name, --base-url, --model, --ask-key or --key-stdin")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.provider(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if p.FromEnv {
				return fmt.Errorf("%q comes from the server's environment: change it there", p.Name)
			}
			// The server puts what it gets in the place of the address and the
			// model, so what does not change goes too.
			body := map[string]any{"name": name, "baseUrl": p.BaseURL, "defaultModel": p.DefaultModel}
			if said("base-url") {
				body["baseUrl"] = baseURL
			}
			if said("model") {
				body["defaultModel"] = model
			}
			if err := key.into(c, body); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws(providerPath(p.ID)), body, nil); err != nil {
				return err
			}
			fmt.Printf("Updated provider %q.\n", p.Name)
			c.tryProvider(cmd.Context(), p.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "new address of the service")
	cmd.Flags().StringVar(&model, "model", "", "new model to use when none is named")
	key.flags(cmd)
	return cmd
}

// tryProvider asks a provider that was just saved for its models, and says what
// came of it. It is saved whatever it answers: some have no list.
func (c *Client) tryProvider(ctx context.Context, id string) {
	var out struct {
		Models []string `json:"models"`
		Tested string   `json:"tested"`
	}
	err := c.Do(ctx, "GET", c.ws(providerPath(id)+"/models?test=1"), nil, &out)
	switch {
	case err != nil:
		fmt.Fprintf(stderr, "note: it is saved, but asking for its models failed: %v\n", err)
	case out.Tested == "address":
		fmt.Println("It answered, but it shows its models to anybody: the first message is what tries the key.")
	case out.Tested == "all":
		fmt.Printf("It answered with %s.\n", plural(len(out.Models), "model", "models"))
	}
}

func providerDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete an AI provider and its key",
		Example: `  capiflow provider delete Claude --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.provider(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if p.FromEnv {
				return fmt.Errorf("%q comes from the server's environment: take it away there", p.Name)
			}
			if err := confirmDelete(yes, "the AI provider", p.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(providerPath(p.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted provider %q.\n", p.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
