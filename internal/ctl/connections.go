package ctl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// Connections: an address, a sign-in or a key of something outside, kept on the
// server for the steps that use it.

// connectionType is a kind of connection and the fields it has.
type connectionType struct {
	Name        string            `json:"name"`
	DisplayName string            `json:"displayName"`
	Fields      []connectionField `json:"fields"`
	// Tests: the server can try one without a step.
	Tests bool `json:"tests,omitempty"`
	// OAuth is there for one that signs in to an account in the browser.
	OAuth any `json:"oauth,omitempty"`
}

type connectionField struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Type        string `json:"type"`
	Required    bool   `json:"required"`
	Secret      bool   `json:"secret"`
	Description string `json:"description"`
	Default     any    `json:"default"`
}

// usual is the value the field has when nothing is said of it, in words: ""
// for one without, and for a secret.
func (f connectionField) usual() string {
	if f.Default == nil || f.Secret {
		return ""
	}
	return fmt.Sprint(f.Default)
}

// label is how a question names the field.
func (f connectionField) label() string {
	if f.Label == "" {
		return f.Name
	}
	return f.Label + " (" + f.Name + ")"
}

func (t connectionType) field(name string) (connectionField, error) {
	for _, f := range t.Fields {
		if f.Name == name {
			return f, nil
		}
	}
	return connectionField{}, fmt.Errorf("a connection of type %s has no field %q (capiflow connection types %s lists them)", t.Name, name, t.Name)
}

func (c *Client) connectionTypes(ctx context.Context) ([]connectionType, error) {
	var list []connectionType
	return list, c.Do(ctx, "GET", "/credential-types", nil, &list)
}

func (c *Client) connectionType(ctx context.Context, name string) (connectionType, error) {
	list, err := c.connectionTypes(ctx)
	if err != nil {
		return connectionType{}, err
	}
	return named(list, name, kindOfThing{"type of connection", "types of connection", "capiflow connection types"},
		func(t connectionType) (string, []string) { return t.Name, []string{t.Name, t.DisplayName} })
}

func (c *Client) connections(ctx context.Context) ([]domain.Credential, error) {
	var list []domain.Credential
	return list, c.Do(ctx, "GET", c.ws("/credentials"), nil, &list)
}

// connection finds one by its name or id.
func (c *Client) connection(ctx context.Context, ref string) (domain.Credential, error) {
	list, err := c.connections(ctx)
	if err != nil {
		return domain.Credential{}, err
	}
	return named(list, ref, kindOfThing{"connection", "connections", "capiflow connection"},
		func(x domain.Credential) (string, []string) { return x.ID, []string{x.Name} })
}

func connectionPath(id string) string { return "/credentials/" + url.PathEscape(id) }

func connectionCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "connection",
		Aliases: []string{"connections", "credential", "credentials"},
		Short:   "Connections the steps use (addresses, sign-ins, keys): list, create, edit, test and delete them",
		Long: `Lists the connections. A connection keeps what a step needs to reach something
outside: an address, a sign-in, a key. It is encrypted on the server, and its secret
fields are never shown again, to anybody.

A step names the connection it uses. A capibox is one too (type capibox): the steps
that ask it for something use the connection chosen in them, or else the only one of
the workspace.`,
		Example: `  capiflow connection
  capiflow connection types
  capiflow connection create box --type capibox --set url=https://box.example.com:7171
  capiflow connection show box
  capiflow connection test box
  capiflow connection edit box --ask apiKey
  capiflow connection delete box --yes`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.connections(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "TYPE", "CHANGED")
				for _, x := range list {
					t.row(x.Name, x.Type, ago(x.UpdatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(connectionTypesCmd(), connectionShowCmd(), connectionCreateCmd(), connectionEditCmd(), connectionTestCmd(),
		connectionConnectCmd(), connectionDisconnectCmd(), connectionDeleteCmd())
	return cmd
}

func connectionTypesCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "types [TYPE]",
		Aliases: []string{"type"},
		Short:   "List the types of connection, or the fields of one",
		Long: `Lists the types of connection with their fields: ! after a field that is required, *
after a secret one. With a type, what each of its fields is.`,
		Example: `  capiflow connection types
  capiflow connection types capibox`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			if len(args) == 1 {
				kind, err := c.connectionType(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return render(output, kind, func(t *table) {
					t.head("FIELD", "LABEL", "REQUIRED", "SECRET", "DEFAULT", "DESCRIPTION")
					for _, f := range kind.Fields {
						t.row(f.Name, f.Label, yesNo(f.Required), yesNo(f.Secret), dash(f.usual()), dash(f.Description))
					}
				})
			}
			list, err := c.connectionTypes(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("TYPE", "NAME", "FIELDS")
				for _, x := range list {
					var fields []string
					for _, f := range x.Fields {
						name := f.Name
						if f.Required {
							name += "!"
						}
						if f.Secret {
							name += "*"
						}
						fields = append(fields, name)
					}
					t.row(x.Name, x.DisplayName, dash(strings.Join(fields, " ")))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// wholeConnection is a connection with what is in it: a secret says only that
// it is there.
type wholeConnection struct {
	Credential domain.Credential `json:"credential"`
	Fields     map[string]any    `json:"fields"`
	// Uses are the steps that name it.
	Uses []struct {
		Workflow string   `json:"workflow"`
		Steps    []string `json:"steps"`
	} `json:"uses,omitempty"`
	OAuth *struct {
		Connected   bool       `json:"connected"`
		Renews      bool       `json:"renews"`
		ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
		ConnectedAt *time.Time `json:"connectedAt,omitempty"`
	} `json:"oauth,omitempty"`
}

func (c *Client) wholeConnection(ctx context.Context, id string) (wholeConnection, error) {
	var x wholeConnection
	return x, c.Do(ctx, "GET", c.ws(connectionPath(id)), nil, &x)
}

func connectionShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a connection: its type, its fields (a secret one is only said to be there) and who uses it",
		Example: `  capiflow connection show "Billing API"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			x, err := c.wholeConnection(cmd.Context(), found.ID)
			if err != nil {
				return err
			}
			return render(output, x, func(t *table) {
				t.row("Name:", x.Credential.Name)
				t.row("Id:", x.Credential.ID)
				t.row("Type:", x.Credential.Type)
				t.row("Changed:", ago(x.Credential.UpdatedAt))
				for _, name := range slices.Sorted(maps.Keys(x.Fields)) {
					t.row(name+":", fmt.Sprint(x.Fields[name])) // a secret comes masked from the server
				}
				if o := x.OAuth; o != nil {
					switch {
					case !o.Connected:
						t.row("Account:", "not connected: capiflow connection connect "+quoted(x.Credential.Name))
					case o.Renews:
						t.row("Account:", "connected; the server renews the access by itself")
					default:
						t.row("Account:", "connected; connect it again when the access ends")
					}
				}
				for _, u := range x.Uses {
					t.row("Used by:", u.Workflow+": "+strings.Join(u.Steps, ", "))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// connectionValues are the flags that give the fields of a connection. A secret
// never has to be in the command, where the shell's history would keep it.
type connectionValues struct {
	sets, ask   []string
	piped, file string
}

func (v *connectionValues) flags(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&v.sets, "set", nil, "FIELD=VALUE (repeat; not for a secret, which the shell's history would keep)")
	cmd.Flags().StringVar(&v.piped, "set-stdin", "", "read the value of this FIELD from standard input")
	cmd.Flags().StringArrayVar(&v.ask, "ask", nil, "ask for this FIELD on the terminal, for a secret without showing what is typed (repeat)")
	cmd.Flags().StringVarP(&v.file, "file", "f", "", "a file of FIELD: VALUE, as YAML or JSON (- for standard input)")
}

// read gives the values that the flags say, checked against the fields the type
// has. What is still to be asked comes from missing.
func (v *connectionValues) read(kind connectionType) (map[string]any, error) {
	if v.piped != "" && v.file == "-" {
		return nil, errors.New("standard input is the file (-f -): put the value in it, or the file somewhere else")
	}
	data := map[string]any{}
	if v.file != "" {
		doc, err := readDoc("", v.file)
		if err != nil {
			return nil, err
		}
		pairs, ok := doc.(map[string]any)
		if !ok {
			return nil, errors.New("the file must have FIELD: VALUE pairs")
		}
		maps.Copy(data, pairs)
	}
	typed, err := keyValues(v.sets, true)
	if err != nil {
		return nil, err
	}
	maps.Copy(data, typed)
	for _, name := range append(slices.Sorted(maps.Keys(data)), append(v.ask, v.piped)...) {
		if name == "" {
			continue
		}
		f, err := kind.field(name)
		if err != nil {
			return nil, err
		}
		if _, ok := typed[name]; ok && f.Secret {
			fmt.Fprintf(stderr, "warning: the shell's history keeps the %s typed with --set; next time leave it out to be asked, or use --set-stdin %s\n", name, name)
		}
	}
	return data, nil
}

// missing are the fields left to ask for: those named with --ask and, for a new
// connection, the required ones that nothing gave. A required one that has a
// usual value takes it, as the form of the panel does.
func (v *connectionValues) missing(kind connectionType, data map[string]any, create bool) []string {
	list := slices.Clone(v.ask)
	if !create {
		return list
	}
	for _, f := range kind.Fields {
		if _, given := data[f.Name]; given || !f.Required || f.Name == v.piped || slices.Contains(list, f.Name) {
			continue
		}
		if usual := f.usual(); usual != "" {
			fmt.Fprintf(stderr, "%s: %s (the usual one; another with --set %s=...)\n", f.label(), usual, f.Name)
			data[f.Name] = f.Default
			continue
		}
		list = append(list, f.Name)
	}
	return list
}

// complete puts in data what is asked on the terminal and what comes from
// standard input.
func (v *connectionValues) complete(c *Client, kind connectionType, data map[string]any, create bool) error {
	left := v.missing(kind, data, create)
	if v.piped != "" || len(left) > 0 {
		c.announceTarget(true) // whoever types a secret sees first which server it goes to
	}
	if v.piped != "" {
		value, err := pipedSecret(v.piped)
		if err != nil {
			return err
		}
		data[v.piped] = value
	}
	for _, name := range left {
		f, err := kind.field(name)
		if err != nil {
			return err
		}
		value, instead := "", "give it with --set "+name+"=VALUE"
		if f.Secret {
			value, err = askSecret(f.label(), "--set-stdin "+name+" < FILE reads it from a file")
		} else if value, err = readLine(f.label()); errors.Is(err, errNoTerminal) {
			err = fmt.Errorf("%w for the %s: %s", err, f.label(), instead)
		}
		if err != nil {
			return err
		}
		data[name] = value
	}
	return nil
}

func connectionCreateCmd() *cobra.Command {
	var kindName string
	var values connectionValues
	cmd := &cobra.Command{
		Use:   "create NAME --type TYPE",
		Short: "Create a connection of a type (capiflow connection types lists them)",
		Long: `Creates a connection. Its type says which fields it has: capiflow connection types
TYPE. Give them with --set FIELD=VALUE, or from a file with -f.

A required field that is left out is asked for, a secret one without showing what is
typed: a secret in the command itself would stay in the shell's history. In a script,
--set-stdin FIELD reads one from standard input.`,
		Example: `  capiflow connection create box --type capibox --set url=https://box.example.com:7171
  capiflow connection create box --type capibox --set url=https://box.example.com:7171 --set-stdin apiKey < box.key
  capiflow connection create "Billing API" --type httpBearer
  capiflow connection create Shop --type httpBasic --set user=bot -f shop-secret.yaml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			kind, err := c.connectionType(cmd.Context(), kindName)
			if err != nil {
				return err
			}
			data, err := values.read(kind)
			if err != nil {
				return err
			}
			if err := values.complete(c, kind, data, true); err != nil {
				return err
			}
			var out domain.Credential
			body := map[string]any{"name": args[0], "type": kind.Name, "data": data}
			if err := c.Do(cmd.Context(), "POST", c.ws("/credentials"), body, &out); err != nil {
				return err
			}
			fmt.Printf("Created connection %q (%s).\n", out.Name, out.Type)
			switch {
			case kind.OAuth != nil:
				fmt.Printf("Connect it to an account: capiflow connection connect %s\n", quoted(out.Name))
			case kind.Tests:
				fmt.Printf("Try it: capiflow connection test %s\n", quoted(out.Name))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kindName, "type", "", "the type of connection")
	_ = cmd.MarkFlagRequired("type")
	values.flags(cmd)
	return cmd
}

func connectionEditCmd() *cobra.Command {
	var name string
	var values connectionValues
	cmd := &cobra.Command{
		Use:   "edit NAME",
		Short: "Change a connection's name or fields (a field left out stays as it is)",
		Long: `Changes a connection. The fields left out keep what they have. A new secret is asked
for with --ask FIELD, which does not show what is typed, or read from standard input
with --set-stdin FIELD.`,
		Example: `  capiflow connection edit box --set url=https://box.example.com
  capiflow connection edit box --ask apiKey
  capiflow connection edit box --set-stdin apiKey < box.key
  capiflow connection edit box --name "Shop's capibox"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" && len(values.sets)+len(values.ask) == 0 && values.piped == "" && values.file == "" {
				return errors.New("nothing to change: use --name, --set, --ask, --set-stdin or -f")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			x, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			kind, err := c.connectionType(cmd.Context(), x.Type)
			if err != nil {
				return err
			}
			data, err := values.read(kind)
			if err != nil {
				return err
			}
			if err := values.complete(c, kind, data, false); err != nil {
				return err
			}
			body, changed := map[string]any{"name": name}, slices.Sorted(maps.Keys(data))
			if len(data) > 0 {
				body["data"] = data
			}
			if name != "" {
				changed = append([]string{"name"}, changed...)
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws(connectionPath(x.ID)), body, nil); err != nil {
				return err
			}
			fmt.Printf("Updated connection %q (%s).\n", x.Name, strings.Join(changed, ", "))
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	values.flags(cmd)
	return cmd
}

func connectionDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a connection (the steps that use it stop working)",
		Example: `  capiflow connection delete Shop --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			x, err := c.wholeConnection(cmd.Context(), found.ID)
			if err != nil {
				return err
			}
			if len(x.Uses) > 0 {
				fmt.Fprintln(stderr, "These steps use it, and do not work without it:")
				for _, u := range x.Uses {
					fmt.Fprintf(stderr, "  %s: %s\n", u.Workflow, strings.Join(u.Steps, ", "))
				}
			}
			if err := confirmDelete(yes, "the connection", found.Name); err != nil {
				return err
			}
			// The person has seen what uses it, so the server need not ask.
			if err := c.Do(cmd.Context(), "DELETE", c.ws(connectionPath(found.ID)+"?confirm=1"), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted connection %q.\n", found.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}

func connectionTestCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "test NAME",
		Short: "Try a connection: the server signs in with it and leaves",
		Long: `The server opens the connection with what it has, as a step would, and closes it.
Nothing is sent, read or changed there. The types that cannot be tried this way are
tried by running a step that uses them.`,
		Example: `  capiflow connection test box`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			x, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(connectionPath(x.ID)+"/test"), map[string]any{}, nil); err != nil {
				return err
			}
			fmt.Printf("%q works.\n", x.Name)
			return nil
		},
	}
}

// connectionConnectCmd gives a connection access to an account: the person says
// yes in the browser, and the command waits for the answer to reach the server.
func connectionConnectCmd() *cobra.Command {
	var noWait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "connect NAME",
		Short: "Connect a connection to an account, in the browser",
		Long: `For a connection that signs in to an account (it has a client ID). Register the
callback address that is printed at the service first. Then open the other address in
a browser and give access. The command ends once the account is connected.`,
		Example: `  capiflow connection connect "Team calendar"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			before, err := c.wholeConnection(cmd.Context(), found.ID)
			if err != nil {
				return err
			}
			var out struct {
				URL         string `json:"url"`
				RedirectURI string `json:"redirectUri"`
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(connectionPath(found.ID)+"/oauth/start"), map[string]any{"origin": strings.TrimRight(c.Server, "/")}, &out); err != nil {
				return err
			}
			fmt.Printf("Callback address, to register at the service: %s\n\nOpen this address in a browser and give access:\n\n%s\n\n", out.RedirectURI, out.URL)
			if noWait {
				return nil
			}
			fmt.Println("Waiting for the account...")
			for deadline := time.Now().Add(timeout); time.Now().Before(deadline); {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(2 * waitEvery):
				}
				x, err := c.wholeConnection(cmd.Context(), found.ID)
				if err != nil {
					return err
				}
				if x.connectedAfter(before) {
					fmt.Printf("Connected %q.\n", found.Name)
					return nil
				}
			}
			return fmt.Errorf("the account was not connected in %s; run the command again when you are ready", timeout)
		},
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "print the addresses and return")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long to wait for the account")
	return cmd
}

// connectedAfter reports whether an account was connected since before was read:
// one that was connected already counts once its date is another.
func (x wholeConnection) connectedAfter(before wholeConnection) bool {
	if x.OAuth == nil || !x.OAuth.Connected || x.OAuth.ConnectedAt == nil {
		return false
	}
	was := before.OAuth
	return was == nil || was.ConnectedAt == nil || x.OAuth.ConnectedAt.After(*was.ConnectedAt)
}

func connectionDisconnectCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "disconnect NAME",
		Short:   "Forget the account a connection is connected to (its other fields stay)",
		Example: `  capiflow connection disconnect "Team calendar"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			x, err := c.connection(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(connectionPath(x.ID)+"/oauth"), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Disconnected %q.\n", x.Name)
			return nil
		},
	}
}
