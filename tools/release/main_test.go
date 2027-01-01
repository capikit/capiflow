package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"aead.dev/minisign"

	"github.com/capikit/release"

	"github.com/capikit/capiflow/internal/config"
	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

// The program, the installer and the page about security have the same key, where
// the tool looks for it.
func TestOneKeyEverywhere(t *testing.T) {
	tool := tool()
	public, err := tool.Program.PublicKey("")
	if err != nil {
		t.Fatal(err)
	}
	if text, err := os.ReadFile(filepath.Join("../..", tool.PublicKey)); err != nil || string(text) != update.Program.Key {
		t.Errorf("%s is not the key of the program: %v", tool.PublicKey, err)
	}
	for _, p := range tool.AlsoIn {
		text, err := os.ReadFile(filepath.Join("../..", p.File))
		if err != nil {
			t.Fatal(err)
		}
		all := regexp.MustCompile(p.Pattern).FindAllStringSubmatch(string(text), -1)
		if len(all) != 1 || all[0][1] != public.String() {
			t.Errorf("%s has %q, and the program %s", p.File, all, public)
		}
	}
}

// Servers look for the list where the tool publishes it, and nothing that was
// published once takes the place of another.
func TestWhereTheListGoes(t *testing.T) {
	lists := tool().Lists
	if len(lists) != 1 || len(lists[0].Replace) != 0 {
		t.Fatalf("%+v", lists)
	}
	where := "https://github.com/" + update.Program.Repository + "/releases/download/" + lists[0].Tag
	if at := config.Load(config.New()).ModulesSource; at != where {
		t.Errorf("servers look in %s, and it goes to %s", at, where)
	}
}

// key gives the program a key of the test.
func key(t *testing.T) minisign.PrivateKey {
	t.Helper()
	public, private, err := minisign.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	before := update.Program.Key
	update.Program.Key = public.String()
	t.Cleanup(func() { update.Program.Key = before })
	return private
}

func ledger(t *testing.T, dir string) (l modules.Ledger) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "modules/versions.json"))
	if err == nil {
		err = json.Unmarshal(b, &l)
	}
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func missing(context.Context) ([]byte, error) { return nil, release.ErrMissing }

func holds(signed []byte) published {
	return func(context.Context) ([]byte, error) { return signed, nil }
}

// packs is the copy of the source, and what tools/modules does there.
func packs(t *testing.T, dir string, list []byte, packages ...string) runner {
	return func(_ context.Context, args ...string) (string, error) {
		if got := strings.Join(args, " "); got != "go run ./tools/modules pack dist/modules" {
			t.Errorf("not expected: %s", got)
		}
		err := os.MkdirAll(filepath.Join(dir, folder), 0o755)
		for _, name := range packages {
			err = errors.Join(err, os.WriteFile(filepath.Join(dir, folder, name), []byte(name), 0o644))
		}
		return "", errors.Join(err, os.WriteFile(filepath.Join(dir, folder, listFile), list, 0o644))
	}
}

func files(t *testing.T, dir string) (names []string) {
	t.Helper()
	all, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		names = append(names, f.Name())
	}
	return names
}

// The signed list of the modules of this repository is, byte for byte, what
// servers read: the list of modules.Pack, with the comment that says which it is.
func TestTheListOfThisRepository(t *testing.T) {
	private := key(t)
	want, packages, err := modules.Pack(os.DirFS("../../modules"), ledger(t, "../.."))
	if err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for name := range packages {
		names = append(names, name)
	}
	slices.Sort(names)
	dir, out := t.TempDir(), t.TempDir()
	made, said, err := listModules(t.Context(), dir, out, packs(t, dir, list, names...), missing)
	if err != nil || !bytes.Equal(made, list) || !strings.Contains(said, "after list 0:\n  airtable 1.0.0\n") {
		t.Fatalf("%q %v", said, err)
	}
	if got := files(t, out); !slices.Equal(got, names) {
		t.Errorf("published: %q", got)
	}
	signed, err := signModules(made, private)
	if err != nil {
		t.Fatal(err)
	}
	before, err := want.Sign(private)
	if err != nil || !bytes.Equal(signed, before) {
		t.Errorf("the signed list is another one: %v", err)
	}
	lines := strings.SplitN(string(signed), "\n", 5)
	if lines[0] != "untrusted comment: signature of capiflow's official modules" || lines[2] != "trusted comment: capiflow modules 1" || lines[4] != string(list) {
		t.Errorf("signed as %q, %q", lines[0], lines[2])
	}
	public, _ := private.Public().(minisign.PublicKey)
	if _, err := modules.OpenCatalog(public, signed); err != nil {
		t.Error(err)
	}
}

// v is a version of a module, whose files are told apart by digest.
func v(version, digest string) modules.CatalogVersion {
	return modules.CatalogVersion{Version: version, Digest: digest}
}

func listOf(serial int, of map[string][]modules.CatalogVersion) modules.Catalog {
	c := modules.Catalog{Serial: serial}
	for _, name := range []string{"ant", "bird", "cat"} {
		if len(of[name]) > 0 {
			c.Modules = append(c.Modules, modules.CatalogModule{Module: name, Versions: of[name]})
		}
	}
	return c
}

func TestWhatIsNewInTheList(t *testing.T) {
	private := key(t)
	type mods = map[string][]modules.CatalogVersion
	sign := func(c modules.Catalog, key minisign.PrivateKey) published {
		t.Helper()
		signed, err := c.Sign(key)
		if err != nil {
			t.Fatal(err)
		}
		return holds(signed)
	}
	now := sign(listOf(4, mods{"ant": {v("1.0.0", "a")}, "bird": {v("1.0.0", "b")}, "cat": {v("1.0.0", "c")}}), private)
	_, stranger, _ := minisign.GenerateKey(rand.Reader)
	for _, c := range []struct {
		name      string
		next      modules.Catalog
		now       published
		out       []string // what is published with the list
		says, err string
	}{
		{"a new version", listOf(5, mods{"ant": {v("1.0.0", "a")}, "bird": {v("1.1.0", "B"), v("1.0.0", "b")}}), now,
			[]string{"bird-1.1.0.zip"}, "List 5 of the modules, after list 4:\n  bird 1.1.0\n", ""},
		{"nothing new", listOf(4, mods{"ant": {v("1.0.0", "a")}}), now, nil, "List 4 of the modules is published already.", ""},
		{"an older source", listOf(3, mods{"ant": {v("1.0.0", "a")}}), now, nil, "List 4 of the modules is published already.", ""},
		{"a version that changed", listOf(5, mods{"ant": {v("1.0.0", "other")}}), now, nil, "", "ant 1.0.0 was published"},
		{"a version that went away", listOf(5, mods{"ant": {v("2.0.0", "A")}}), now, nil, "", "ant 1.0.0 was published"},
		{"the first list", listOf(1, mods{"ant": {v("1.0.0", "a")}}), missing, []string{"ant-1.0.0.zip"}, "after list 0:", ""},
		{"a list of another key", listOf(4, mods{"ant": {v("1.0.0", "a")}}), sign(listOf(4, mods{"ant": {v("1.0.0", "a")}}), stranger),
			[]string{"ant-1.0.0.zip"}, "not signed with the key of this source", ""},
		{"no answer", listOf(5, mods{"ant": {v("1.0.0", "a")}}), func(context.Context) ([]byte, error) { return nil, errors.New("no network") }, nil, "", "no network"},
		{"no list", modules.Catalog{}, now, nil, "", "not a list of modules"},
	} {
		dir, out := t.TempDir(), t.TempDir()
		list, err := json.Marshal(c.next)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, m := range c.next.Modules {
			names = append(names, modules.PackageName(m.Module, m.Versions[0].Version))
		}
		made, said, err := listModules(t.Context(), dir, out, packs(t, dir, list, names...), c.now)
		if c.err != "" {
			if err == nil || made != nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if err != nil || !strings.Contains(said, c.says) || (made != nil) != (c.out != nil) {
			t.Errorf("%s: %q %v", c.name, said, err)
		}
		if got := files(t, out); !slices.Equal(got, c.out) {
			t.Errorf("%s: published %q", c.name, got)
		}
	}
	broken := func(context.Context, ...string) (string, error) {
		return "", errors.New("ant changed: give it a new version")
	}
	if _, _, err := listModules(t.Context(), t.TempDir(), t.TempDir(), broken, now); err == nil || !strings.Contains(err.Error(), "new version") {
		t.Errorf("a module that changed: %v", err)
	}
	empty := func(context.Context, ...string) (string, error) { return "", nil }
	if _, _, err := listModules(t.Context(), t.TempDir(), t.TempDir(), empty, now); err == nil {
		t.Error("there was no list")
	}
}

// A version waits for its modules: servers must have at least its list.
func TestModulesGoBeforeAVersion(t *testing.T) {
	private := key(t)
	dir := t.TempDir()
	versions := filepath.Join(dir, "modules/versions.json")
	if err := errors.Join(os.MkdirAll(filepath.Dir(versions), 0o755), os.WriteFile(versions, []byte(`{"serial": 4}`), 0o644)); err != nil {
		t.Fatal(err)
	}
	at := func(serial int, key minisign.PrivateKey) published {
		signed, err := listOf(serial, map[string][]modules.CatalogVersion{"ant": {v("1.0.0", "a")}}).Sign(key)
		if err != nil {
			t.Fatal(err)
		}
		return holds(signed)
	}
	for _, serial := range []int{4, 5} {
		if err := modulesAreOut(t.Context(), dir, at(serial, private)); err != nil {
			t.Errorf("list %d: %v", serial, err)
		}
	}
	_, stranger, _ := minisign.GenerateKey(rand.Reader)
	for name, get := range map[string]published{"older": at(3, private), "none": missing, "of another key": at(4, stranger)} {
		if err := modulesAreOut(t.Context(), dir, get); err == nil || !strings.Contains(err.Error(), "make sign-modules") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := os.WriteFile(versions, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if modulesAreOut(t.Context(), dir, at(4, private)) == nil || modulesAreOut(t.Context(), t.TempDir(), at(4, private)) == nil {
		t.Error("the versions of the modules could not be read")
	}
}

func TestSignsOnlyModules(t *testing.T) {
	private := key(t)
	for _, bad := range []string{"", "{", "{}", `{"serial":4}`, `{"serial":0,"modules":[{"module":"ant","versions":[{}]}]}`, `{"serial":4,"modules":[{"module":"ant"}]}`, "abc  capiflow_linux_amd64\n"} {
		if signed, err := signModules([]byte(bad), private); err == nil || signed != nil {
			t.Errorf("signed %q", bad)
		}
	}
}
