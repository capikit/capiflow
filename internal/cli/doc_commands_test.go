package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// Commands of the program capiflow came from, and what the renaming left
// behind: to name one is always a mistake.
var goneCommands = []string{"capi", "capiflow", "container", "containers", "context", "ctl", "deployment", "domain", "domains",
	"firewall", "image", "images", "infra", "job", "jobs", "network", "networks", "pod", "quota", "route", "secret", "secrets",
	"volume", "volumes"}

var (
	capiRe = regexp.MustCompile(`(^|[^\w./-])capiflow((?: [a-z][a-z0-9-]*)+)`)
	// What a page of Markdown marks as commands: a block, or a few words.
	codeRe = regexp.MustCompile("(?s)```bash\n.*?```|`[^`\n]+`")
)

// The service runs as a user called capiflow too: sudo -u capiflow capiflow local
// restore. Another word of the same length keeps the positions.
func withoutUser(text string) string { return strings.ReplaceAll(text, "-u capiflow ", "-u service ") }

// Every command the documentation, the help texts and the panel mention
// exists, under its current name: an older form (hidden, kept for scripts)
// or a command that does not exist fails here. The program and its command have
// the same name, so "capiflow answers" is a sentence: a first word that is no
// command is one only in code, after sudo, or when it was a command once.
func TestMentionedCommandsExist(t *testing.T) {
	root := newRoot()
	root.InitDefaultCompletionCmd() // cobra adds it when it runs
	var files []string
	for _, f := range []string{"README.md", "AGENTS.md", "deploy/config.example.yaml", "deploy/install.sh"} {
		files = append(files, filepath.Join("..", "..", f))
	}
	for _, dir := range []string{"docs", "internal", "modules"} {
		filepath.WalkDir(filepath.Join("..", "..", dir), func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".svelte-kit" || d.Name() == "build") {
				if d != nil && d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			switch {
			case strings.HasSuffix(p, "_test.go"), strings.HasSuffix(p, "internal/cli/root.go"), strings.HasSuffix(p, "internal/ctl/tree.go"):
			case strings.HasSuffix(p, ".go"), strings.HasSuffix(p, ".md"), strings.HasSuffix(p, ".svelte"), strings.HasSuffix(p, ".ts"), strings.HasSuffix(p, ".yaml"):
				files = append(files, p)
			}
			return nil
		})
	}
	seen := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := withoutUser(string(b))
		check := func(from, to int, code bool) {
			for _, m := range capiRe.FindAllStringSubmatchIndex(text[from:to], -1) {
				at, words := from+m[2], strings.Fields(text[from+m[4]:from+m[5]])
				if strings.HasPrefix(text[from+m[5]:], "://") {
					words = words[:len(words)-1] // the address of a server called capiflow
				}
				if len(words) == 0 {
					continue
				}
				strict := code || strings.HasSuffix(text[:from+m[3]], "sudo ")
				if child(root, words[0]) == nil && !strict && !slices.Contains(goneCommands, words[0]) {
					continue // a sentence about capiflow
				}
				if words[0] == "is" {
					continue // a message that a page quotes: `capiflow is running`
				}
				seen++
				if problem := checkPath(root, words, strict); problem != "" {
					t.Errorf("%s:%d: capiflow %s: %s", f, 1+strings.Count(text[:at+1], "\n"), strings.Join(words, " "), problem)
				}
			}
		}
		from := 0
		if strings.HasSuffix(f, ".md") {
			for _, m := range codeRe.FindAllStringIndex(text, -1) {
				check(from, m[0], false)
				check(m[0], m[1], true)
				from = m[1]
			}
		}
		check(from, len(text), false)
	}
	if seen < 200 {
		t.Fatalf("only %d mentions found: is the search broken?", seen)
	}
}

// checkPath follows words down the command tree. A word that is no command may
// be what the last one takes; strict says that it is not the rest of a sentence,
// so after a command that only has others it has to be one of them.
func checkPath(root *cobra.Command, words []string, strict bool) string {
	c := root
	for _, w := range words {
		next := child(c, w)
		switch {
		case next == nil && c == root:
			return "no such command"
		case next == nil && strict && c.HasAvailableSubCommands() && !c.Runnable():
			return "no " + w + " in " + c.CommandPath()
		case next == nil:
			return ""
		case next.Hidden:
			return "a hidden command"
		}
		c = next
	}
	return ""
}

func child(c *cobra.Command, w string) *cobra.Command {
	for _, s := range c.Commands() {
		if s.Name() == w || s.HasAlias(w) {
			return s
		}
	}
	return nil
}

// Every example in a command's help can be typed as it is: the command is
// there and takes the flags shown.
func TestHelpExamplesExist(t *testing.T) {
	root := newRoot()
	root.InitDefaultCompletionCmd() // cobra adds it when it runs
	seen := 0
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		for _, line := range strings.Split(c.Example, "\n") {
			line = withoutUser(line)
			i := strings.Index(line, "capiflow ")
			if i < 0 {
				continue
			}
			line, _, _ = strings.Cut(line[i:], "  #")
			line, _, _ = strings.Cut(line, " | ")
			words := strings.Fields(regexp.MustCompile(`"[^"]*"|'[^']*'`).ReplaceAllString(line, "x"))[1:]
			found, _, err := root.Find(words)
			if err != nil || found == root {
				t.Errorf("help of %q: %s: no such command", c.CommandPath(), line)
				continue
			}
			seen++
			found.InitDefaultHelpFlag()
			for _, w := range words {
				if w == "--" || w == "&&" {
					break
				}
				name, _, _ := strings.Cut(strings.TrimLeft(w, "-"), "=")
				if strings.HasPrefix(w, "--") && found.Flags().Lookup(name) == nil && found.InheritedFlags().Lookup(name) == nil {
					t.Errorf("help of %q: %s: no flag --%s", c.CommandPath(), line, name)
				}
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	if seen < 100 {
		t.Fatalf("only %d examples found", seen)
	}
}
