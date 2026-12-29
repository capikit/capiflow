package ctl

import (
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// module is a node module as the server lists it.
type module struct {
	Module  string   `json:"module"`
	Version string   `json:"version"`
	Name    string   `json:"name"`
	Hosts   []string `json:"hosts"`
	// OwnServer: it also reaches the server written in its connection.
	OwnServer bool     `json:"ownServer"`
	Nodes     []string `json:"nodes"`
	Source    string   `json:"source"`
	// Included: it is in the signed list of official modules.
	Included  bool   `json:"included"`
	Installed bool   `json:"installed"`
	Community bool   `json:"community"`
	Update    string `json:"update"`
	// Needs is the version of capiflow that one which cannot be installed yet
	// asks for.
	Needs string `json:"needs"`
	Error string `json:"error"`
}

// state says whether its steps can be used.
func (m module) state() string {
	switch {
	case m.Error != "":
		return "error: " + m.Error
	case m.Community:
		return "community"
	case !m.Included:
		return "installed" // put by hand in the server's folder
	case m.Needs != "":
		return "official, needs capiflow " + m.Needs
	}
	state := "official"
	if !m.Installed {
		state += ", not installed"
	}
	if m.Update != "" {
		state += ", " + m.Update + " available"
	}
	return state
}

func moduleCmd() *cobra.Command {
	var output string
	var installed bool
	cmd := &cobra.Command{
		Use:     "module",
		Aliases: []string{"modules"},
		Short:   "Modules, which add steps for one tool or service: list those of the server",
		Long: `Lists the modules of the server. A module adds steps and types of connection for one
tool or service, to every workspace.

Installing or removing one takes an administrator signed in to the panel (Settings >
Server > Modules). An API key cannot do it, so that a leaked key cannot add code to
the server. An official module is downloaded when it is installed and checked against
a signed list; a server without internet reads them from a folder (modules.source in
its configuration).`,
		Example: `  capiflow module
  capiflow module --installed`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var all []module
			if err := c.Do(cmd.Context(), "GET", "/modules", nil, &all); err != nil {
				return err
			}
			list := []module{}
			for _, m := range all {
				if !installed || m.Installed || !m.Included {
					list = append(list, m)
				}
			}
			return render(output, list, func(t *table) {
				t.head("MODULE", "VERSION", "NAME", "STEPS", "REACHES", "STATE")
				for _, m := range list {
					reaches := m.Hosts
					if m.OwnServer {
						reaches = append(reaches, "your own server")
					}
					t.row(m.Module, m.Version, m.Name, strconv.Itoa(len(m.Nodes)), dash(strings.Join(reaches, ", ")), m.state())
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().BoolVar(&installed, "installed", false, "only those whose steps can be used")
	return cmd
}
