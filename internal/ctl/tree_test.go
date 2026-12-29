package ctl

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// wholeTree is the client's part of the command line.
func wholeTree() *cobra.Command {
	root := &cobra.Command{Use: "capiflow", SilenceErrors: true, SilenceUsage: true}
	GlobalFlags(root)
	root.AddGroup(HelpGroups()...)
	root.AddCommand(Commands(map[string]string{"x": "1"})...)
	return root
}

// eachCommand calls do for every command below c.
func eachCommand(c *cobra.Command, do func(*cobra.Command)) {
	for _, sub := range c.Commands() {
		do(sub)
		eachCommand(sub, do)
	}
}

// The help shows the commands under their headings, in the order somebody new
// needs them.
func TestCommandTree(t *testing.T) {
	root := wholeTree()
	var got []string
	for _, g := range root.Groups() {
		var names []string
		for _, c := range root.Commands() {
			if c.GroupID == g.ID {
				names = append(names, c.Name())
			}
		}
		got = append(got, g.Title+" "+strings.Join(names, " "))
	}
	want := []string{
		"Servers (which server a command acts on: capiflow status): login logout status use",
		"What you build: workflow table app room",
		"Running it, and talking to the assistant: execution assistant",
		"What it uses: connection provider module",
		"Your keys, the workspace and the server: key workspace admin",
		"Files and reference: apply diff export explain api",
		"This machine (runs here, not through a context): ", // internal/cli adds it
	}
	if !slices.Equal(got, want) {
		t.Errorf("the headings and their commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range root.Commands() {
		if c.GroupID == "" {
			t.Errorf("%s is under no heading", c.Name())
		}
		if c.Annotations["x"] == "" {
			t.Errorf("%s would read the server's own settings", c.Name())
		}
	}

	for _, path := range []string{
		"workflow list", "workflow show", "workflow create", "workflow edit", "workflow move", "workflow run", "workflow publish", "workflow activate", "workflow deactivate",
		"workflow versions", "workflow restore", "workflow resources", "workflow export", "workflow delete",
		"table list", "table show", "table create", "table edit", "table move", "table import", "table export", "table uses", "table delete",
		"table row list", "table row create", "table row edit", "table row delete",
		"app list", "app show", "app move", "app access", "app address", "app versions", "app restore", "app export", "app delete",
		"app link list", "app link create", "app link delete", "app media list", "app media upload", "app media delete",
		"room list", "room show", "room create", "room say", "room log", "room delete",
		"execution list", "execution show", "execution logs", "execution stop", "execution wait list", "execution wait approve", "execution wait reject", "execution wait resume",
		"assistant ask", "assistant stop", "assistant clear", "assistant compact", "assistant check",
		"assistant interactions list", "assistant interactions approve", "assistant interactions reject", "assistant interactions answer",
		"connection list", "connection show", "connection types", "connection create", "connection edit", "connection test", "connection connect", "connection disconnect", "connection delete",
		"provider list", "provider kinds", "provider models", "provider create", "provider edit", "provider delete", "module list", "key",
		"workspace list", "workspace show", "workspace create", "workspace edit", "workspace use", "workspace leave", "workspace delete", "workspace audit",
		"workspace member list", "workspace member add", "workspace member edit", "workspace member delete",
		"workspace project list", "workspace project show", "workspace project create", "workspace project edit", "workspace project delete",
		"workspace folder list", "workspace folder create", "workspace folder edit", "workspace folder move", "workspace folder delete",
		"admin update", "admin update list", "admin user list", "admin user show", "admin user edit", "admin user disable", "admin user enable", "admin user signout",
		"admin invite list", "admin invite delete", "admin backup list", "admin backup create", "admin backup download", "admin backup delete", "admin backup settings",
		"admin capibox show", "admin capibox set", "admin capibox test", "admin capibox remove", "admin manifest", "admin audit",
	} {
		if c, rest, err := root.Find(strings.Fields(path)); err != nil || len(rest) > 0 || c.CommandPath() != "capiflow "+path {
			t.Errorf("capiflow %s: not found (%v, %v)", path, rest, err)
		}
	}
	// What people type out of habit.
	for path, want := range map[string]string{"workflow ls": "list", "wf rm": "delete", "table get": "show", "workflows": "workflow", "executions": "execution", "chat": "assistant",
		"workflow unpublish": "deactivate", "app picture add": "upload", "credentials": "connection", "execution approvals": "wait", "ws": "workspace", "workspace members ls": "list",
		"admin backups rm": "delete", "admin capibox delete": "remove"} {
		if c, _, err := root.Find(strings.Fields(path)); err != nil || c.Name() != want {
			t.Errorf("capiflow %s is %v, want %s", path, c.CommandPath(), want)
		}
	}
	// These are of capibox and of capinfra, or were elsewhere before: each
	// thing has one place.
	for _, path := range []string{"infra", "container", "domain", "job", "run", "running", "ps", "image", "build", "registry", "volume", "secret", "config", "network", "service",
		"firewall", "addresses", "events", "top", "update", "auth", "ctl", "settings", "logs", "media", "folder", "project"} {
		if c, _, _ := root.Find([]string{path}); c != nil && c != root {
			t.Errorf("capiflow %s answers", path)
		}
	}
	for _, path := range []string{"workflow execution", "workflow assistant", "workflow attach", "workspace connection", "workspace provider", "workspace media", "workspace quota",
		"workspace key", "workspace member set-role", "workspace project rename", "admin module", "admin https", "table list-rows", "assistant interactions show"} {
		if _, rest, err := root.Find(strings.Fields(path)); err == nil && len(rest) == 0 {
			t.Errorf("capiflow %s answers", path)
		}
	}
}

// Every group speaks the same way: no two commands answer to one name, the
// short forms work everywhere and a wrong word is named.
func TestGroupsSpeakTheSame(t *testing.T) {
	root := wholeTree()
	eachCommand(root, func(c *cobra.Command) {
		seen := map[string]bool{}
		for _, s := range c.Commands() {
			for _, n := range append([]string{s.Name()}, s.Aliases...) {
				if seen[n] {
					t.Errorf("%s: two commands answer to %q", c.CommandPath(), n)
				}
				seen[n] = true
			}
		}
		if s := short[c.Name()]; s != "" && !c.HasAlias(s) {
			t.Errorf("%s does not answer to %s", c.CommandPath(), s)
		}
	})
	for args, want := range map[string]string{
		"workflow restar report":                    `unknown command "restar" for "capiflow workflow" (it has: list, show, create, edit, move, run, `,
		"workspace member insert ana --role editor": `unknown command "insert" for "capiflow workspace member" (it has: list, add, edit, delete)`,
		"admin invite make --days 3":                `unknown command "make" for "capiflow admin invite" (it has: list, delete)`,
	} {
		root.SetArgs(strings.Fields(args))
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("capiflow %s: %v, want %s", args, err, want)
		}
	}
	// A group that does nothing alone shows its help, and only alone.
	for _, group := range []string{"admin", "table row"} {
		if out, _, err := run(t, strings.Fields(group)...); err != nil || !strings.Contains(out, "Available Commands:") {
			t.Errorf("capiflow %s: %v\n%s", group, err, out)
		}
		if out, _, err := run(t, append(strings.Fields(group), "nope")...); err == nil || out != "" || !strings.Contains(err.Error(), `unknown command "nope" for "capiflow `+group+`" (it has: `) {
			t.Errorf("capiflow %s nope: %v\n%s", group, err, out)
		}
	}
	// A flag that is not there is still what is wrong with a right command.
	root.SetArgs([]string{"workflow", "list", "--nope"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "unknown flag: --nope") {
		t.Errorf("a wrong flag: %v", err)
	}
}

// The wrong number of words is answered with how the command is written.
func TestWrongWordsShowHowItIsWritten(t *testing.T) {
	for args, want := range map[string]string{
		"workflow show":                          "something is missing: capiflow workflow show NAME",
		"workflow create":                        "something is missing: capiflow workflow create NAME",
		"table import a":                         "something is missing: capiflow table import NAME FILE.csv",
		"execution wait approve":                 "something is missing: capiflow execution wait approve ID",
		"workflow delete report news":            "too many words (a name or a text with spaces goes in quotes): capiflow workflow delete NAME",
		"use Harbor Coffee":                      "too many words (a name or a text with spaces goes in quotes): capiflow use [WORKSPACE | SERVER | SERVER/WORKSPACE]",
		"workspace project create Harbor Coffee": "too many words (a name or a text with spaces goes in quotes): capiflow workspace project create NAME",
		"status workflow":                        `capiflow status takes no words, only flags: "workflow" is one too many (capiflow status --help)`,
		"workflow list report":                   "this lists all of them; one alone: capiflow workflow show report",
		"app link ls":                            "something is missing: capiflow app link list APP",
		"room ls Plans":                          "this lists all of them; one alone: capiflow room show Plans",
	} {
		if out, _, err := run(t, strings.Fields(args)...); err == nil || !strings.HasPrefix(err.Error(), want) || out != "" {
			t.Errorf("capiflow %s: %v, want %s\n%s", args, err, want, out)
		}
	}
	eachCommand(wholeTree(), func(c *cobra.Command) {
		if c.Args == nil {
			t.Errorf("%s takes any words and says nothing of the ones it does not use", c.CommandPath())
		}
	})
}

// "list" says what it lists in every group, each in its own words.
func TestListSaysWhat(t *testing.T) {
	said := map[string]string{}
	eachCommand(wholeTree(), func(c *cobra.Command) {
		if c.Name() != "list" {
			return
		}
		if other, ok := said[c.Short]; ok || len(c.Short) < 12 || strings.HasPrefix(c.Short, " (") {
			t.Errorf("%s says %q, like %q", c.CommandPath(), c.Short, other)
		}
		said[c.Short] = c.CommandPath()
	})
	// The groups of listSays, table row and admin update.
	if want := len(listSays) + 2; len(said) != want {
		t.Errorf("%d lists, want %d: %v", len(said), want, said)
	}
}

// The words are those of this product: what a sister program does is only named
// where one of them is meant.
func TestWordsOfTheHelp(t *testing.T) {
	others := regexp.MustCompile(`(?i)\b(containers?|domains?|jobs?|volumes?|pods?|deployments?|replicas?|quotas?|firewalls?|infra(structure)?|instance administrators?|capivaraflow)\b`)
	root := wholeTree()
	eachCommand(root, func(c *cobra.Command) {
		text := c.Short + "\n" + c.Long + "\n" + c.Example + "\n" + c.LocalFlags().FlagUsages()
		if w := others.FindString(text); w != "" && !strings.Contains(text, "capibox") {
			t.Errorf("%s says %q", c.CommandPath(), w)
		}
		if strings.HasSuffix(c.Short, ".") || c.Short == "" || strings.ToUpper(c.Short[:1]) != c.Short[:1] {
			t.Errorf("%s: %q is not said like the others", c.CommandPath(), c.Short)
		}
		if strings.Contains(c.Use, " ") && c.Example == "" {
			t.Errorf("%s takes more than its name and has no example", c.CommandPath())
		}
		for _, l := range strings.Split(c.Long, "\n") {
			if len([]rune(l)) > 100 {
				t.Errorf("%s: a line of %d characters: %s", c.CommandPath(), len([]rune(l)), l)
			}
		}
	})
}

// shellWords splits a line as a shell does; what is in $( ) becomes "x".
func shellWords(line string) []string {
	line = regexp.MustCompile(`\$\([^)]*\)`).ReplaceAllString(line, "x")
	var out []string
	var word strings.Builder
	quote, in := rune(0), false
	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '\'' || r == '"'):
			quote, in = r, true
		case quote == 0 && r == ' ':
			if in {
				out = append(out, word.String())
			}
			word.Reset()
			in = false
		default:
			word.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, word.String())
	}
	return out
}

// Every example can be typed as it is: the command is the one it is shown
// for, or one that is there, and it takes those words and flags.
func TestExamplesCanBeTyped(t *testing.T) {
	seen := 0
	eachCommand(wholeTree(), func(c *cobra.Command) {
		own := false
		for _, line := range strings.Split(c.Example, "\n") {
			_, typed, ok := strings.Cut(line, "capiflow ")
			if !ok || strings.HasPrefix(typed, "local ") || strings.Contains(line, "/opt/capiflow") { // of internal/cli; a path
				continue
			}
			for _, end := range []string{"  #", "   #", " | ", " && ", " > ", " < "} {
				typed, _, _ = strings.Cut(typed, end)
			}
			words := shellWords(typed)
			at, rest, err := wholeTree().Find(words) // a fresh one: flags keep what was typed
			if err != nil {
				t.Errorf("help of %s: capiflow %s: %v", c.CommandPath(), typed, err)
				continue
			}
			seen++
			own = own || at.CommandPath() == c.CommandPath() || strings.HasPrefix(at.CommandPath(), c.CommandPath()+" ")
			if err := at.ParseFlags(rest); err != nil {
				t.Errorf("help of %s: capiflow %s: %v", c.CommandPath(), typed, err)
				continue
			}
			if err := at.ValidateArgs(at.Flags().Args()); err != nil {
				t.Errorf("help of %s: capiflow %s: %v", c.CommandPath(), typed, err)
			}
		}
		if c.Example != "" && !own {
			t.Errorf("no example of %s is about it:\n%s", c.CommandPath(), c.Example)
		}
	})
	if seen < 150 {
		t.Errorf("only %d examples were tried", seen)
	}
}
