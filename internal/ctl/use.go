package ctl

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
)

// Which workspace a command acts on. A login is good for every workspace of
// its account, so choosing another needs only its name: "capiflow use NAME" for
// the commands that follow, --workspace NAME for one of them.

// workspace is one as the server lists it to a login.
type workspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

// wsNames are the names of workspaces, for a message.
func wsNames(ws []workspace) string {
	var n []string
	for _, w := range ws {
		n = append(n, w.Name)
	}
	return cmp.Or(strings.Join(n, ", "), "none")
}

// workspaceID is an id, which needs no question to the server.
var workspaceID = regexp.MustCompile(`^(?:[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}|system)$`)

// chosen is this machine's own server with the workspace chosen for it.
func (f *ctlFile) chosen(s Settings) Settings {
	if f.Local != nil && s.Server != "" {
		s.Workspace, s.WorkspaceName = f.Local.Workspace, f.Local.WorkspaceName
	}
	return s
}

// workspaces are those the login may use.
func (c *Client) workspaces(ctx context.Context) ([]workspace, error) {
	var list []workspace
	err := c.Do(ctx, "GET", "/workspaces", nil, &list)
	return list, err
}

// pick finds a workspace by its id or its name (as written, else in any case).
func pick(list []workspace, name string) (workspace, bool) {
	for _, same := range []func(workspace) bool{
		func(w workspace) bool { return w.ID == name },
		func(w workspace) bool { return w.Name == name },
		func(w workspace) bool { return strings.EqualFold(w.Name, name) },
	} {
		if i := slices.IndexFunc(list, same); i >= 0 {
			return list[i], true
		}
	}
	return workspace{}, false
}

// settle turns the workspace asked for by name into the one it is.
func (c *Client) settle(ctx context.Context) error {
	if c.asked == "" {
		return nil
	}
	list, err := c.workspaces(ctx)
	if err != nil {
		return err
	}
	w, ok := pick(list, c.asked)
	if !ok {
		return fmt.Errorf("no workspace named %q in %s (yours: %s)", c.asked, c.Context, wsNames(list))
	}
	c.Workspace, c.WorkspaceName, c.asked = w.ID, w.Name, ""
	return nil
}

// onlyWorkspace takes the workspace of a login that reaches a single one.
// With several it says which: guessing would act on the wrong one.
func (c *Client) onlyWorkspace(ctx context.Context) error {
	list, err := c.workspaces(ctx)
	if err != nil {
		return err
	}
	switch len(list) {
	case 0:
		return fmt.Errorf("no workspace in %s is open to this login", c.Context)
	case 1:
		c.Workspace, c.WorkspaceName = list[0].ID, list[0].Name
		return nil
	}
	how := "capiflow use NAME, or --workspace NAME for one command"
	if environmentDecides() {
		how = "--workspace NAME, or CAPIFLOW_WORKSPACE=NAME in the environment"
	}
	return fmt.Errorf("no workspace chosen in %s (yours: %s): choose with %s", c.Context, wsNames(list), how)
}

// workspaceName is the name of the workspace in use, asked for when only its
// id is known ("" when the server does not say).
func (c *Client) workspaceName() string {
	if c.WorkspaceName == "" && c.Workspace != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if list, err := c.workspaces(ctx); err == nil {
			if w, ok := pick(list, c.Workspace); ok {
				c.WorkspaceName = w.Name
			}
		}
	}
	return c.WorkspaceName
}

// useWorkspace saves the workspace the next commands act on, and its server
// as the current one.
func useWorkspace(name string, w workspace) error {
	f, _, err := readCtlFile()
	if err != nil {
		return err
	}
	saved := false
	for i := range f.Contexts {
		if f.Contexts[i].Name == name {
			f.Contexts[i].Workspace, f.Contexts[i].WorkspaceName, saved = w.ID, w.Name, true
		}
	}
	if !saved {
		if name != LocalContext {
			return fmt.Errorf("the login to %s comes from the environment, not from capiflow login: set CAPIFLOW_WORKSPACE=%q instead", name, w.Name)
		}
		f.Local = &localChoice{Workspace: w.ID, WorkspaceName: w.Name}
	}
	f.Current = name
	_, err = writeCtlFile(f)
	return err
}

// lastWorkspace is the one in use in a saved login ("" without one).
func lastWorkspace(name string) string {
	f, _, err := readCtlFile()
	if err != nil {
		return ""
	}
	c, _ := f.find(name)
	return c.Workspace
}

// switchTo makes a workspace of the server s the one in use.
func switchTo(ctx context.Context, s Settings, name string) error {
	c, err := NewClient(s)
	if err != nil {
		return err
	}
	list, err := c.workspaces(ctx)
	if err != nil {
		return err
	}
	w, ok := pick(list, name)
	if !ok {
		return fmt.Errorf("no workspace named %q in %s (yours: %s)%s", name, s.Context, wsNames(list), elsewhere(ctx, s.Context, name))
	}
	if err := useWorkspace(s.Context, w); err != nil {
		return err
	}
	fmt.Printf("Now in the workspace %s of %s (%s).\n", w.Name, s.Context, c.Server)
	warnEnvironment()
	return nil
}

// warnEnvironment says that the environment still decides, when it does.
func warnEnvironment() {
	for _, k := range []string{"CAPIFLOW_WORKSPACE", "CAPIFLOW_SERVER"} {
		if os.Getenv(k) != "" {
			fmt.Fprintf(stderr, "Note: %s is set in this terminal and wins over what capiflow use chooses (unset %s).\n", k, k)
		}
	}
}

// elsewhere names the other server that has a workspace of this name, or the
// servers there are when none does.
func elsewhere(ctx context.Context, but, name string) string {
	entries, err := listContexts()
	if err != nil {
		return ""
	}
	found := make([]string, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		if e.Context == but {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := NewClient(e.Settings)
			if err != nil {
				return
			}
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if list, err := c.workspaces(ctx); err == nil {
				if w, ok := pick(list, name); ok {
					found[i] = e.Context + "/" + w.Name
				}
			}
		}()
	}
	wg.Wait()
	found = slices.DeleteFunc(found, func(s string) bool { return s == "" })
	switch {
	case len(found) > 0:
		return "; there is one in another server: capiflow use " + quoted(found[0])
	case len(entries) > 1:
		return "; servers you are signed in to: " + strings.Join(contextNames(), ", ")
	}
	return ""
}

// quoted writes a name as the shell takes it.
func quoted(name string) string {
	if strings.ContainsAny(name, " \t'\"$&|;()<>*?#~`\\") {
		return `"` + strings.NewReplacer(`"`, `\"`, `$`, `\$`, "`", "\\`", `\`, `\\`).Replace(name) + `"`
	}
	return name
}

// contextSettings are those of the named server, or of this machine's own.
func contextSettings(name string) (s Settings, found bool, err error) {
	f, path, err := readCtlFile()
	if err != nil {
		return s, false, err
	}
	if c, ok := f.find(name); ok {
		return c.settings(path), true, nil
	}
	if name != LocalContext {
		return s, false, nil
	}
	ls, denied, ok := localSettings()
	if !ok {
		if denied != "" {
			return s, false, fmt.Errorf(`context "local": this server's %s is readable only by its user: run sudo capiflow ...`, denied)
		}
		return s, false, errors.New(`context "local": no capiflow server on this machine (its data_dir/ctl.yaml was not found)`)
	}
	return f.chosen(ls), true, nil
}

// useCmd lists the servers and workspaces, and switches to one.
func useCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "use [WORKSPACE | SERVER | SERVER/WORKSPACE]",
		Short: "List your servers and workspaces, or switch to another one (no new login)",
		Long: `Alone, it lists the servers you are signed in to and the workspaces of the one
in use, with * on the ones the next commands act on. With a name it switches,
until another "capiflow use":

  capiflow use Marketing          a workspace of the current server
  capiflow use prod               another server, in the workspace last used there
  capiflow use prod/Marketing     both at once

One login covers all your workspaces of a server, so switching never signs in
again. When a server and a workspace have the same name, the server is meant:
"capiflow workspace use NAME" always means a workspace. To act somewhere else for
one command only, add --workspace NAME or --context SERVER to it.`,
		Example: `  capiflow use
  capiflow use Marketing
  capiflow use prod/Marketing
  capiflow use local            # this machine's own server`,
		Args: cobra.MaximumNArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return append(contextNames(), workspaceNames(cmd.Context())...), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return listServers(cmd.Context(), output)
			}
			if cmd.Flags().Changed("output") {
				return errors.New("-o goes with capiflow use alone, which lists the servers and workspaces")
			}
			name := args[0]
			if server, ws, both := strings.Cut(name, "/"); both && ws != "" {
				if s, ok, err := contextSettings(server); err != nil {
					return err
				} else if ok {
					return switchTo(cmd.Context(), s, ws)
				}
			}
			s, ok, err := contextSettings(name)
			if err != nil {
				return err
			}
			if ok {
				f, _, err := readCtlFile()
				if err != nil {
					return err
				}
				f.Current = name
				if _, err := writeCtlFile(f); err != nil {
					return err
				}
				where := ""
				if s.WorkspaceName != "" {
					where = ", in the workspace " + s.WorkspaceName
				}
				fmt.Printf("Switched to %s (%s)%s.\n", name, s.Server, where)
				warnEnvironment()
				return nil
			}
			if s, err = here(); err != nil {
				return fmt.Errorf("no server named %q (%s)", name, knownNames())
			}
			return switchTo(cmd.Context(), s, name)
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// listServers shows every server of the logins, asked at the same time, and
// the workspaces of the one in use.
func listServers(ctx context.Context, output string) error {
	entries, err := listContexts()
	if err != nil {
		return err
	}
	list := make([]contextStatus, len(entries))
	warnedVersion = true // the versions are in the list
	var wg sync.WaitGroup
	for i, e := range entries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			list[i] = probe(ctx, e)
		}()
	}
	wg.Wait()
	out := struct {
		Contexts []contextStatus `json:"contexts"`
		CLI      cliVersion      `json:"cli"`
	}{list, cliVersion{Version}}
	return render(output, out, func(t *table) { printServers(t, list) })
}

func printServers(t *table, list []contextStatus) {
	if len(list) == 0 {
		t.row("Not signed in to any server yet: capiflow login URL")
		return
	}
	star := func(on bool) string {
		if on {
			return "*"
		}
		return ""
	}
	t.head("", "SERVER", "ADDRESS", "ACCOUNT", "VERSION", "UPDATE")
	var current *contextStatus
	for i, s := range list {
		version, upd := cmp.Or(s.Error, s.Version, "unknown"), ""
		if s.Paused {
			version += " (paused)"
		}
		if s.UpdateAvailable {
			upd = s.Latest + " available"
		}
		if s.Current {
			current = &list[i]
		}
		t.row(star(s.Current), s.Name, s.Server, dash(s.Account), version, upd)
	}
	t.flush()
	if current == nil {
		fmt.Println("\nNone is in use: choose one with capiflow use SERVER")
		return
	}
	if len(current.Workspaces) > 0 {
		fmt.Println()
		t.head("", "WORKSPACE", "ROLE")
		for _, w := range current.Workspaces {
			t.row(star(w.Current), w.Name, w.Role)
		}
		t.flush()
	}
	switch {
	case current.Environment:
		fmt.Println("\nThe environment of this terminal chooses (CAPIFLOW_SERVER, CAPIFLOW_TOKEN, CAPIFLOW_WORKSPACE) and wins over capiflow use.")
		if len(current.Workspaces) > 1 {
			fmt.Println("Another workspace: --workspace NAME for one command, or CAPIFLOW_WORKSPACE=NAME")
		}
	case len(list) > 1:
		fmt.Println("\nSwitch, without a new login: capiflow use WORKSPACE, capiflow use SERVER or capiflow use SERVER/WORKSPACE")
	case len(current.Workspaces) > 1:
		fmt.Println("\nSwitch, without a new login: capiflow use WORKSPACE")
	}
	if olderThan(Version, current.Version) {
		fmt.Printf("\nThis capiflow is %s, older than the server's %s. Run: capiflow local update\n", Version, current.Version)
	}
}

// here is the server in use, whatever workspace was asked for.
func here() (Settings, error) {
	s, err := Load()
	s.asked = ""
	return s, err
}

// useWorkspaceCmd is "capiflow workspace use": the same switch, where the name
// is always a workspace's.
func useWorkspaceCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "use NAME",
		Short:   "Switch to another workspace of this server (no new login)",
		Example: `  capiflow workspace use Marketing`,
		Args:    cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			return workspaceNames(cmd.Context()), cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := here()
			if err != nil {
				return err
			}
			return switchTo(cmd.Context(), s, args[0])
		},
	}
}

// workspaceNames are those of the server in use, for the shell to complete.
func workspaceNames(ctx context.Context) []string {
	s, err := here()
	if err != nil {
		return nil
	}
	c, err := NewClient(s)
	if err != nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	warnedVersion = true
	list, _ := c.workspaces(ctx)
	var out []string
	for _, w := range list {
		out = append(out, w.Name)
	}
	return out
}

// --- an empty list ------------------------------------------------------------------

// itemsIn is how many items an answer that is a list has, and -1 when it is
// something else.
func itemsIn(data []byte) int {
	data = bytes.TrimSpace(data)
	if bytes.Equal(data, []byte("null")) {
		return 0
	}
	if len(data) == 0 || data[0] != '[' {
		return -1
	}
	var items []json.RawMessage
	if json.Unmarshal(data, &items) != nil {
		return -1
	}
	return len(items)
}

// explainEmpty says, under a list with nothing in it, in which workspace it
// looked and which others have some: the usual reason for a list that should
// not be empty is being in another workspace.
func (c *Client) explainEmpty() {
	if quiet || wholeServer || c.emptyList == "" || c.workspaceName() == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	all, err := c.workspaces(ctx)
	if err != nil {
		return
	}
	some := make([]string, len(all))
	first := make([]string, len(all))
	var wg sync.WaitGroup
	for i, w := range all {
		if w.ID == c.Workspace {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			other, err := NewClient(c.Settings)
			if err != nil {
				return
			}
			other.Workspace, other.WorkspaceName = w.ID, w.Name
			var items []json.RawMessage
			if other.Do(ctx, "GET", other.ws(c.emptyList), nil, &items) == nil && len(items) > 0 {
				some[i], first[i] = fmt.Sprintf("%s (%d)", w.Name, len(items)), w.Name
			}
		}()
	}
	wg.Wait()
	fmt.Fprintf(stderr, "Nothing here: this is the workspace %s.\n", c.workspaceName())
	blank := func(s string) bool { return s == "" }
	some, first = slices.DeleteFunc(some, blank), slices.DeleteFunc(first, blank)
	if len(some) > 0 {
		how := "Switch with: capiflow use "
		if environmentDecides() {
			how = "Look there with: --workspace " // capiflow use would change nothing here
		}
		fmt.Fprintf(stderr, "There is something in: %s. %s%s\n", strings.Join(some, ", "), how, quoted(first[0]))
	}
}
