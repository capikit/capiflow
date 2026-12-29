package ctl

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// Groups of the command line: the headings of "capiflow --help".
const (
	GroupContext = "context"
	GroupBuild   = "build"
	GroupRunning = "running"
	GroupUses    = "uses"
	GroupAccount = "account"
	GroupFiles   = "files"
	GroupServer  = "server"
)

// HelpGroups are the headings of "capiflow --help", in order.
func HelpGroups() []*cobra.Group {
	return []*cobra.Group{
		{ID: GroupContext, Title: "Servers (which server a command acts on: capiflow status):"},
		{ID: GroupBuild, Title: "What you build:"},
		{ID: GroupRunning, Title: "Running it, and talking to the assistant:"},
		{ID: GroupUses, Title: "What it uses:"},
		{ID: GroupAccount, Title: "Your keys, the workspace and the server:"},
		{ID: GroupFiles, Title: "Files and reference:"},
		{ID: GroupServer, Title: "This machine (runs here, not through a context):"},
	}
}

// Commands builds the client commands of capiflow: a group for each kind of
// thing, all with the same verbs (list, show, create, edit, delete), and those
// about the server, the workspace and files. annotations marks them as not
// needing the server's config file.
func Commands(annotations map[string]string) []*cobra.Command {
	cobra.EnableCommandSorting = false // the order below is the order of the help
	var out []*cobra.Command
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			out = append(out, c)
		}
	}
	add(GroupContext, loginCmd(), logoutCmd(), statusCmd(), useCmd())
	add(GroupBuild, workflowCmd(), tableCmd(), appCmd(), roomCmd())
	add(GroupRunning, executionCmd(), assistantCmd())
	add(GroupUses, connectionCmd(), providerCmd(), moduleCmd())
	add(GroupAccount, keyCmd(), workspaceCmd(), adminCmd())
	add(GroupFiles, applyCmd(), diffCmd(), exportCmd(), explainCmd(), apiCmd())

	for _, c := range out {
		normalize(c)
		c.Annotations = annotations
		c.SilenceUsage = true
	}
	return out
}

func adminCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Administer the server: its version, accounts, invites, backups, capibox, manifests folder and activity log",
		Long: `What concerns the server as a whole, for its administrators. It acts on the
server in use, from any machine; what has to be done on the server itself is in
capiflow local.`,
		Example: `  capiflow admin update
  capiflow admin user
  capiflow admin backup create
  capiflow admin capibox
  capiflow admin audit`,
	}
	cmd.AddCommand(updateCmd(), userCmd(), inviteCmd(), backupCmd(), capiboxCmd(), manifestCmd(), auditCmd(true))
	return cmd
}

// short are the forms people type out of habit: they work in every group.
var short = map[string]string{"list": "ls", "show": "get", "delete": "rm"}

// normalize gives every group the same words: the short forms of its verbs,
// "list" where the group lists when called alone, and errors that say what to
// type instead.
func normalize(c *cobra.Command) {
	if says := listSays[c.CommandPath()]; says != "" && child(c, "list") == nil {
		list := &cobra.Command{
			Use:   strings.Replace(c.Use, c.Name(), "list", 1),
			Short: says + " (the same as capiflow " + c.CommandPath() + " alone)",
			Args:  c.Args,
			RunE:  c.RunE,
		}
		if list.Use != "list" { // it takes a word: shown with the one of the group
			first, _, _ := strings.Cut(c.Example, "\n")
			list.Example = strings.Replace(first, c.CommandPath(), c.CommandPath()+" list", 1)
		}
		list.Flags().AddFlagSet(c.LocalNonPersistentFlags())
		subs := c.Commands()
		c.RemoveCommand(subs...)
		c.AddCommand(append([]*cobra.Command{list}, subs...)...)
	}
	for _, sub := range c.Commands() {
		if s := short[sub.Name()]; s != "" {
			sub.Aliases = append(sub.Aliases, s)
		}
		normalize(sub)
	}
	if c.HasSubCommands() {
		// "capiflow workspace member ad --role editor" would only hear that
		// --role is unknown: say that the word before it is not a command.
		c.SetFlagErrorFunc(func(at *cobra.Command, err error) error {
			if words := at.Flags().Args(); at.HasSubCommands() && len(words) > 0 {
				return notACommand(at, words[0])
			}
			return err
		})
		if !c.Runnable() {
			// Alone it shows its help, and so did a wrong word after it, as
			// if all had gone well: a script would not notice.
			c.Run, c.Args = func(c *cobra.Command, _ []string) { _ = c.Help() }, cobra.NoArgs
			c.DisableFlagsInUseLine = true
		}
	}
	if check := c.Args; check != nil {
		c.Args = func(c *cobra.Command, words []string) error {
			if err := check(c, words); err != nil {
				return sayHow(c, words, err)
			}
			return nil
		}
	}
}

// notACommand refuses a word that no command of a group answers to.
func notACommand(group *cobra.Command, word string) error {
	var has []string
	for _, s := range group.Commands() {
		if s.IsAvailableCommand() {
			has = append(has, s.Name())
		}
	}
	return fmt.Errorf("unknown command %q for %q (it has: %s)", word, group.CommandPath(), strings.Join(has, ", "))
}

// counted is how cobra refuses a number of words: "accepts 1 arg(s), received
// 0", "requires at least 2 arg(s), only received 1".
var counted = regexp.MustCompile(`(\d+) arg\(s\).* received (\d+)`)

// sayHow turns what cobra says of the words it was given, which names nothing,
// into how the command is written. What a command says itself stays.
func sayHow(c *cobra.Command, words []string, err error) error {
	n := counted.FindStringSubmatch(err.Error())
	if n == nil {
		switch {
		case !strings.HasPrefix(err.Error(), "unknown command"):
			return err
		case c.HasSubCommands():
			return notACommand(c, words[0])
		case c.Name() == "list" && child(c.Parent(), "show") != nil:
			return fmt.Errorf("this lists all of them; one alone: %s show %s", c.Parent().CommandPath(), quoted(strings.Join(words, " ")))
		}
		return fmt.Errorf("%s takes no words, only flags: %q is one too many (%[1]s --help)", c.CommandPath(), words[0])
	}
	written := strings.TrimSuffix(c.UseLine(), " [flags]")
	takes, _ := strconv.Atoi(n[1])
	if got, _ := strconv.Atoi(n[2]); got <= takes {
		return errors.New("something is missing: " + written)
	}
	return errors.New("too many words (a name or a text with spaces goes in quotes): " + written)
}

// listSays is what "list" shows in each group that lists when called alone.
var listSays = map[string]string{
	"workflow":               "List the workflows, whether each is on and how it ran last",
	"table":                  "List the tables, their columns and how many rows each has",
	"app":                    "List the apps, who can open each and where",
	"app link":               "List the personal links of an app",
	"app media":              "List the workspace's pictures",
	"room":                   "List the rooms",
	"execution":              "List the executions, the newest first",
	"execution wait":         "List the executions that wait for an answer",
	"assistant interactions": "List what the assistant asks",
	"connection":             "List the connections",
	"provider":               "List the AI providers",
	"module":                 "List the modules",
	"workspace":              "List your workspaces",
	"workspace member":       "List the workspace's members and their roles",
	"workspace project":      "List the workspace's projects",
	"workspace folder":       "List the folders of a project",
	"admin user":             "List the server's accounts",
	"admin invite":           "List the invites",
	"admin backup":           "List the backups, where they are and when the next one is made",
}

// child is the command of a group with this name, nil when it has none.
func child(group *cobra.Command, name string) *cobra.Command {
	for _, c := range group.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}
