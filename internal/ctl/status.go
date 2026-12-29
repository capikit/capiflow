package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// contextStatus is a server as capiflow status and capiflow use tell it.
type contextStatus struct {
	Name    string `json:"name"`
	Current bool   `json:"current"`
	Local   bool   `json:"local,omitempty"`
	// Environment: CAPIFLOW_SERVER, _TOKEN or _WORKSPACE say to use it.
	Environment bool   `json:"environment,omitempty"`
	Server      string `json:"server"`
	// Workspace is the id of the one in use on this server; Workspaces are
	// all the login may use.
	Workspace  string            `json:"workspace,omitempty"`
	Workspaces []workspaceStatus `json:"workspaces,omitempty"`
	Account    string            `json:"account,omitempty"`
	Admin      bool              `json:"admin,omitempty"`
	Reachable  bool              `json:"reachable"`
	Version    string            `json:"version,omitempty"`
	Paused     bool              `json:"paused,omitempty"` // nothing starts by itself on it
	Error      string            `json:"error,omitempty"`
	// Latest is set when the server reports a newer release (only
	// administrators are told).
	Latest          string `json:"latest,omitempty"`
	UpdateAvailable bool   `json:"updateAvailable"`

	err error // why it did not answer as it should
}

// workspaceStatus is a workspace of a server in capiflow use.
type workspaceStatus struct {
	workspace
	Current bool `json:"current"` // the one in use on its server
}

// probe asks a context's server who the login is, which workspaces it may use
// and which version the server runs, and, for an administrator, whether a
// newer release exists.
func probe(ctx context.Context, e contextEntry) contextStatus {
	st := contextStatus{Name: e.Context, Current: e.Current, Local: e.Local, Environment: e.Environment, Server: e.Server, Workspace: e.Workspace}
	c, err := NewClient(e.Settings)
	if err != nil {
		st.Error, st.err = err.Error(), err
		return st
	}
	c.Context = "" // reading only: no target line
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	var me struct {
		User struct {
			Name    string `json:"name"`
			Email   string `json:"email"`
			IsAdmin bool   `json:"isAdmin"`
		} `json:"user"`
		Workspaces []workspace `json:"workspaces"`
		Paused     bool        `json:"paused"`
	}
	if err := c.Do(ctx, "GET", "/auth/me", nil, &me); err != nil {
		st.Error, st.err = "unreachable", err
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			st.Reachable, st.Error = true, apiErr.Error()
			if apiErr.Status == http.StatusUnauthorized {
				st.Error = "the key was refused: capiflow login again"
			}
		}
		return st
	}
	st.Reachable, st.Admin, st.Version, st.Paused = true, me.User.IsAdmin, c.LastVersion, me.Paused
	st.Account = cmp.Or(me.User.Email, me.User.Name)
	switch w, ok := pick(me.Workspaces, e.asked); {
	case ok:
		st.Workspace = w.ID // asked for by name
	case e.Workspace == "" && e.asked == "" && len(me.Workspaces) == 1:
		st.Workspace = me.Workspaces[0].ID // the only one there is
	}
	for _, w := range me.Workspaces {
		st.Workspaces = append(st.Workspaces, workspaceStatus{w, w.ID == st.Workspace})
	}
	if me.User.IsAdmin {
		var up updateStatus
		if c.Do(ctx, "GET", "/update", nil, &up) == nil {
			if st.Version == "" {
				st.Version = up.Current
			}
			if up.Available && up.Latest != nil {
				st.UpdateAvailable, st.Latest = true, up.Latest.Version
			}
		}
	}
	return st
}

// inUse is the workspace in use on the server, when it is one of the login's.
func (s contextStatus) inUse() *workspace {
	for _, w := range s.Workspaces {
		if w.Current {
			return &w.workspace
		}
	}
	return nil
}

// ServerVersion asks the server of the context in use for its version,
// quickly: capiflow version prints it when there is a context.
func ServerVersion(ctx context.Context) (name, server, version string, err error) {
	s, err := Load()
	if err != nil {
		return "", "", "", err
	}
	c, err := NewClient(s)
	if err != nil {
		return "", "", "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	warnedVersion = true
	if err := c.Do(ctx, "GET", "/auth/me", nil, nil); err != nil {
		return s.Context, c.Server, "", err
	}
	return s.Context, c.Server, c.LastVersion, nil
}

// overview is how a workspace does.
type overview struct {
	Contents domain.WorkspaceContents `json:"contents"`
	// Off are the workflows that were published and are turned off; Drafts, the
	// ones that never were.
	Off    int `json:"off"`
	Drafts int `json:"drafts"`
	// Waiting is how many times an execution waits for somebody's answer.
	Waiting int       `json:"waiting"`
	Failing []trouble `json:"failing"`
}

// trouble is a workflow that keeps failing.
type trouble struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	failing
	More string `json:"more"` // the command that shows more
}

// wholeStatus is what capiflow status -o json prints.
type wholeStatus struct {
	Server    contextStatus `json:"server"`
	Workspace *workspace    `json:"workspace,omitempty"`
	CLI       cliVersion    `json:"cli"`
	*overview               // only when the server gave it
}

type cliVersion struct {
	Version string `json:"version"`
}

func statusCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Where you are and how things are: the server, the workspace, what it has, what is failing",
		Long: `Shows the server and the workspace the next commands act on, then what the
workspace has: its workflows (on, off, and drafts that were never published), the
executions under way and those that wait for an answer, tables, apps and
connections. The workflows that keep failing follow, each with the reason and the
command that shows more.

capiflow use lists the other servers and workspaces, and switches to one.`,
		Example: `  capiflow status
  capiflow status -o json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s, err := Load()
			if err != nil {
				return err
			}
			warnedVersion = true // it is part of the answer
			out := wholeStatus{CLI: cliVersion{Version}}
			out.Server = probe(cmd.Context(), contextEntry{Settings: s, Current: true, Local: s.Context == LocalContext, Environment: environmentDecides()})
			out.Workspace = out.Server.inUse()
			failure := out.Server.err
			switch {
			case failure != nil:
			case out.Workspace != nil:
				out.overview, failure = overviewOf(cmd.Context(), s, *out.Workspace)
			case s.asked != "":
				failure = fmt.Errorf("no workspace named %q in %s (yours: %s)", s.asked, s.Context, out.Server.names())
			}
			if forPrograms(output) {
				out.Server.Workspace, out.Server.Workspaces = "", nil // said once, beside it
				return errors.Join(render(output, out, nil), failure)
			}
			out.print()
			return failure
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// overviewOf asks how a workspace does.
func overviewOf(ctx context.Context, s Settings, w workspace) (*overview, error) {
	s.Workspace, s.WorkspaceName, s.asked = w.ID, w.Name, ""
	c, err := NewClient(s)
	if err != nil {
		return nil, err
	}
	whole, err := c.wholeWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	list, err := c.workflows(ctx, "")
	if err != nil {
		return nil, err
	}
	waits, err := c.waits(ctx, "")
	if err != nil {
		return nil, err
	}
	o := overview{Contents: whole.Contents, Failing: []trouble{}}
	for _, w := range waits {
		if w.Kind == "approval" { // the others wait for a call or for a date
			o.Waiting++
		}
	}
	for _, w := range list {
		switch w.state() {
		case "inactive":
			o.Off++
		case "draft":
			o.Drafts++
		}
		if w.Failing == nil {
			continue
		}
		more := "capiflow workflow show " + quoted(w.Name)
		if id := w.Failing.ExecutionID; id != "" {
			more = "capiflow execution logs " + id
		}
		o.Failing = append(o.Failing, trouble{ID: w.ID, Name: w.Name, failing: *w.Failing, More: more})
	}
	return &o, nil
}

// names are the workspaces of the login, for a message.
func (s contextStatus) names() string {
	var list []workspace
	for _, w := range s.Workspaces {
		list = append(list, w.workspace)
	}
	return wsNames(list)
}

func say(label, text string) { fmt.Printf("%-13s%s\n", label+":", text) }

func (s wholeStatus) print() {
	at := fmt.Sprintf("%s (%s)", s.Server.Name, s.Server.Server)
	if s.Server.Environment {
		at += ", chosen by the environment of this terminal"
	}
	say("Server", at)
	if s.Server.err != nil {
		return // the error says the rest
	}
	say("Version", s.versions())
	if s.Server.Paused {
		say("Paused", "it starts nothing by itself (paused, in its settings)")
	}
	switch {
	case s.Workspace != nil:
		say("Workspace", fmt.Sprintf("%s (your role: %s)", s.Workspace.Name, s.Workspace.Role))
	case len(s.Server.Workspaces) == 0:
		say("Workspace", "none yet: capiflow workspace create NAME")
	default:
		say("Workspace", fmt.Sprintf("none chosen: capiflow use NAME (yours: %s)", s.Server.names()))
	}
	if s.overview != nil {
		fmt.Println()
		s.overview.print()
	}
}

// versions is the server's version, this command's when it is another, and
// the release to update to.
func (s wholeStatus) versions() string {
	out := cmp.Or(s.Server.Version, "unknown")
	if s.Server.Version != "" && s.Server.Version != s.CLI.Version {
		out += "; this command is " + s.CLI.Version
		if olderThan(s.CLI.Version, s.Server.Version) {
			out += " (update it with: capiflow local update)"
		}
	}
	if s.Server.UpdateAvailable {
		out += "; " + s.Server.Latest + " is out (capiflow admin update)"
	}
	return out
}

func (o overview) print() {
	has := o.Contents
	if has.Workflows+has.Tables+has.Apps+has.Connections == 0 {
		fmt.Println(`Nothing is here yet. Say what you want: capiflow assistant ask "Every weekday at 8, save the dollar rate in a table"`)
		return
	}
	// in is a number with what it is made of.
	in := func(n int, parts ...string) string {
		parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" || strings.HasPrefix(p, "0 ") })
		if len(parts) == 0 {
			return strconv.Itoa(n)
		}
		return fmt.Sprintf("%d (%s)", n, strings.Join(parts, ", "))
	}
	if has.Workflows > 0 {
		say("Workflows", in(has.Workflows, fmt.Sprintf("%d on", has.Active), fmt.Sprintf("%d off", o.Off), plural(o.Drafts, "draft", "drafts")))
	}
	if has.Runs > 0 {
		line := fmt.Sprintf("%d under way (capiflow execution)", has.Runs)
		if o.Waiting > 0 {
			line += "; " + plural(o.Waiting, "waits", "wait") + " for an answer (capiflow execution wait)"
		}
		say("Executions", line)
	}
	if has.Tables > 0 {
		say("Tables", in(has.Tables, plural(int(has.Rows), "row", "rows")))
	}
	if has.Apps > 0 {
		say("Apps", in(has.Apps))
	}
	if has.Connections > 0 {
		say("Connections", in(has.Connections))
	}
	switch {
	case len(o.Failing) > 0:
		fmt.Printf("\nFailing (%d):\n", len(o.Failing))
		for _, t := range o.Failing {
			fmt.Printf("  %s: %s\n      %s\n", t.Name, t.why(), t.More)
		}
	case has.Active > 0:
		fmt.Println("\nNo workflow is failing.")
	}
}

// why says what fails, and when it is tried again.
func (f failing) why() string {
	out := f.count()
	if f.Error != "" {
		out += ": " + oneLine(f.Error, 200)
	}
	if f.NextTry != nil {
		out += " (tried again at " + f.NextTry.Local().Format("2006-01-02 15:04") + ")"
	}
	return out
}
