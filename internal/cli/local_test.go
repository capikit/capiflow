package cli

import (
	"strings"
	"testing"
)

// The commands are where the help says, under the names the panel uses, and
// names of things capiflow does not have answer nothing.
func TestCommandSections(t *testing.T) {
	root := newRoot()
	for _, path := range []string{
		"login", "logout", "status", "use",
		"workflow publish", "table row create", "app media upload", "room say",
		"execution logs", "assistant ask",
		"connection test", "provider models", "module list", "module new", "module check",
		"key", "workspace member add", "workspace project list", "workspace audit",
		"admin update list", "admin user signout", "admin invite", "admin backup settings", "admin capibox", "admin manifest", "admin audit",
		"apply", "diff", "export", "explain", "api", "version",
		"local install", "local run", "local start", "local user create", "local config init",
		"local recover", "local restore", "local keygen", "local rotate-master-key", "local update",
	} {
		c, rest, err := root.Find(strings.Fields(path))
		if err != nil || len(rest) != 0 || c.Hidden || c.CommandPath() != "capiflow "+path {
			t.Errorf("capiflow %s: found %q rest %v hidden %v err %v", path, c.CommandPath(), rest, c != nil && c.Hidden, err)
		}
	}
	for _, path := range []string{"server", "install", "update", "ctl", "serve", "user", "infra", "container", "domain", "job",
		"volume", "secret", "build", "image", "network", "quota"} {
		if c, _, _ := root.Find([]string{path}); c != nil && c != root {
			t.Errorf("capiflow %s answers", path)
		}
	}
	// What acts on this machine or on files of it never reads the server's config.
	for _, path := range []string{"local install", "module new"} {
		c, _, _ := root.Find(strings.Fields(path))
		for c != nil && c.Annotations[noConfig] == "" {
			c = c.Parent()
		}
		if c == nil {
			t.Errorf("capiflow %s reads the config", path)
		}
	}
}
