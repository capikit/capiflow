package ctl

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

func loginCmd() *cobra.Command {
	var s Settings
	var name string
	var withToken bool
	cmd := &cobra.Command{
		Use:   "login URL",
		Short: "Sign in to a server through the browser and save it as a context",
		Long: `Signs this terminal in to a capiflow server and saves the login as a
context: a name for that server (by default its host[:port], or --name), which
becomes the current context. Every command then acts on the current context;
see them all with "capiflow use", switch with "capiflow use NAME", or pick one for
a single command with --context NAME.

One login covers every workspace of your account in that server: choose one
with "capiflow use WORKSPACE" (or --workspace NAME for a single command). Signing
in again is not needed.

It shows a code and opens the panel in the browser: check the code and press
Authorize there, and the terminal gets its own API key (revocable in
Settings > My account > API keys). Without a browser here, open the address it
prints on any device. Logging in again to a saved server replaces its key.

On the server itself no login is needed: capiflow reads the server's
data_dir/ctl.yaml (see ctl_file) as the context "local".

For scripts, pipe an API key instead:

  echo "$TOKEN" | capiflow login https://capiflow.example.com

or do not log in at all: set CAPIFLOW_SERVER and CAPIFLOW_TOKEN. When the key
reaches several workspaces, choose one with --workspace NAME or
CAPIFLOW_WORKSPACE.

The contexts are kept in ~/.config/capiflow/ctl.yaml, readable by you only.`,
		Example: `  capiflow login https://capiflow.example.com
  capiflow login https://capiflow.example.com --name prod
  capiflow login http://localhost:7272 --name dev --workspace Marketing
  capiflow login https://capiflow.example.com --with-token   # type an API key`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				s.Server = args[0]
			}
			if s.Server == "" {
				return errors.New("name the server: capiflow login https://capiflow.example.com")
			}
			if !strings.Contains(s.Server, "://") {
				s.Server = "https://" + s.Server
				if isLocal(s.Server) {
					s.Server = "http://" + strings.TrimPrefix(s.Server, "https://")
				}
			}
			ctxName, err := contextFor(s.Server, name)
			if err != nil {
				return err
			}
			approvedWS := ""
			if s.Token == "" {
				if _, typed := terminal(); withToken || !typed {
					tok, err := readToken()
					if err != nil {
						return err
					}
					s.Token = tok
				} else {
					tok, ws, _, err := browserLogin(cmd.Context(), s)
					if err != nil {
						return err
					}
					s.Token, approvedWS = tok, ws
				}
			}
			c, err := NewClient(s)
			if err != nil {
				return err
			}
			var me struct {
				User struct {
					Name  string `json:"name"`
					Email string `json:"email"`
				} `json:"user"`
				Workspaces []workspace `json:"workspaces"`
			}
			if err := c.Do(cmd.Context(), "GET", "/auth/me", nil, &me); err != nil {
				return err
			}
			if len(me.Workspaces) == 0 {
				return errors.New("this account belongs to no workspace")
			}
			// The workspace asked for; else the one chosen in the browser, the
			// one this server's last login was using, or the first.
			chosen := me.Workspaces[0]
			for _, id := range []string{lastWorkspace(ctxName), approvedWS} {
				if w, ok := pick(me.Workspaces, id); ok && id != "" {
					chosen = w
				}
			}
			if workspaceFlag != "" {
				w, ok := pick(me.Workspaces, workspaceFlag)
				if !ok {
					return fmt.Errorf("no workspace named %q (yours: %s)", workspaceFlag, wsNames(me.Workspaces))
				}
				chosen = w
			}
			c.Settings.Workspace, c.Settings.WorkspaceName = chosen.ID, chosen.Name
			c.Settings.Context = ctxName
			file, err := Save(c.Settings)
			if err != nil {
				return err
			}
			fmt.Printf("Logged in to %s as %s, workspace %q (%s).\nSaved as the context %q, now the current one, in %s.\n", c.Server, me.User.Name, chosen.Name, chosen.Role, ctxName, file)
			if len(me.Workspaces) > 1 {
				fmt.Printf("This login covers all your workspaces (%s): switch with capiflow use NAME.\n", wsNames(me.Workspaces))
			}
			if c.Insecure {
				fmt.Fprintln(stderr, "warning: --insecure: the server's certificate is not checked. Use it only for tests.")
			}
			if strings.HasPrefix(c.Server, "http://") && !isLocal(c.Server) {
				fmt.Fprintln(stderr, "warning: the connection is not encrypted (http://); the token can be read on the network. Use https://.")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&s.Server, "server", "", "server address, e.g. https://capiflow.example.com (or give it as the argument)")
	cmd.Flags().StringVar(&s.Token, "token", "", "API key instead of the browser (prefer --with-token, so it stays out of the shell history)")
	cmd.Flags().BoolVar(&withToken, "with-token", false, "type or pipe an API key instead of signing in through the browser")
	cmd.Flags().StringVar(&name, "name", "", "name of the context (default: the server's host[:port])")
	cmd.Flags().BoolVar(&s.Insecure, "insecure", false, "do not check the TLS certificate (self-signed test servers only)")
	return cmd
}

func isLocal(server string) bool {
	u, err := url.Parse(server)
	if err != nil {
		return false
	}
	h := u.Hostname()
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// readToken reads an API key: typed without being shown, or the first line
// of what is piped in.
func readToken() (string, error) {
	none := errors.New("no API key given")
	key, err := readHidden("API key")
	if errors.Is(err, errNoTerminal) {
		none = fmt.Errorf("%w: pipe one in, or run this in a terminal to sign in through the browser", none)
		if key, err = bufio.NewReader(os.Stdin).ReadString('\n'); err == io.EOF {
			err = nil
		}
	}
	if key = strings.TrimSpace(key); err == nil && key == "" {
		err = none
	}
	return key, err
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout [NAME]",
		Short: "Forget a context (without a name, the current one)",
		Long: `Forgets a saved context: its server address and API key are removed from
ctl.yaml. The API key itself still works until it is deleted in the panel
(Settings > My account > API keys). The context "local" (this machine's server)
is not saved and cannot be forgotten.`,
		Example: `  capiflow logout
  capiflow logout staging`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			f, _, err := readCtlFile()
			if err != nil {
				return err
			}
			name := contextFlag
			if len(args) == 1 {
				name = args[0]
			}
			if name == "" {
				name = f.Current
			}
			if name == "" {
				return errors.New("no current context to log out of; name one (capiflow use lists them)")
			}
			c, ok := f.find(name)
			if !ok {
				if name == LocalContext {
					return errors.New(`"local" is this machine's server, read from its data_dir/ctl.yaml: there is no login to forget`)
				}
				return fmt.Errorf("no context named %q (%s)", name, knownNames())
			}
			keep := f.Contexts[:0]
			for _, x := range f.Contexts {
				if x.Name != name {
					keep = append(keep, x)
				}
			}
			f.Contexts = keep
			wasCurrent := f.Current == name
			if wasCurrent {
				f.Current = ""
			}
			if _, err := writeCtlFile(f); err != nil {
				return err
			}
			fmt.Printf("Logged out of %s (%s). The API key itself still works until it is deleted in the panel.\n", name, c.Server)
			if wasCurrent && len(f.Contexts) > 0 {
				fmt.Printf("There is no current context now: choose one with capiflow use NAME (%s).\n", strings.Join(f.names(), ", "))
			}
			return nil
		},
	}
}
