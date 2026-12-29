package main

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aead.dev/minisign"

	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

// Making or opening a key takes seconds and 1 GB, so that nobody tries many
// passwords: the tests do it as few times as they can.
const password = "a long made-up one"

// say answers what is asked, in order.
func say(answers ...string) asker {
	return func(string) (string, error) { a := answers[0]; answers = answers[1:]; return a, nil }
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func missing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// trust makes servers know this key, during the test.
func trust(t *testing.T, k minisign.PublicKey) {
	was := known
	known = func() (minisign.PublicKey, error) { return k, nil }
	t.Cleanup(func() { known = was })
}

// The whole way: the key is made once, opens with its password before
// anything runs, and signs only what the check lets through.
func TestFromTheKeyToTheSignatures(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("CAPIKIT_RELEASE_KEY", "")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	if err := os.MkdirAll(filepath.Dir(publicKey), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"new"}, say(password, password)); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "config", "capikit", "release.key")
	if st, err := os.Stat(key); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("the key is not where it should be, for its owner alone: %v %v", st, err)
	}
	if err := run([]string{"new"}, say()); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Errorf("a second key took the place of the first: %v", err)
	}
	pub, err := minisign.PublicKeyFromFile(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	trust(t, pub)
	t.Setenv("CAPIKIT_RELEASE_KEY", filepath.Join(dir, "moved.key"))
	if err := os.Rename(key, filepath.Join(dir, "moved.key")); err != nil {
		t.Fatal(err)
	}

	const text = "abc  capiflow_linux_amd64\n"
	sums := filepath.Join(dir, "SHA256SUMS")
	check := func(script string) []string {
		return []string{"sign", "v1.2.3", sums, "--", "sh", "-c", script, "sh", sums}
	}
	const make = `echo "abc  capiflow_linux_amd64" > "$1"`
	if err := run(check(make), say("another password")); err == nil || !missing(sums) {
		t.Errorf("the check ran before the key was open: %v", err)
	}
	signature := filepath.Join(dir, update.SignatureFile)
	if err := run(check(make+"; exit 1"), say(password)); err == nil || !missing(signature) {
		t.Errorf("signed what the check refused: %v", err)
	}
	if err := run(check(make), say(password)); err != nil {
		t.Fatal(err)
	}
	sig, _ := os.ReadFile(signature)
	if err := update.VerifySums(pub, "v1.2.3", []byte(text), sig); err != nil {
		t.Error(err)
	}
	if err := update.VerifySums(pub, "v1.2.4", []byte(text), sig); err == nil {
		t.Error("the signature of one version was good for another")
	}

	list := filepath.Join(dir, "catalog.json")
	write(t, list, `{"serial":4,"modules":[{"module":"bird"}]}`)
	if err := run([]string{"modules", list}, say(password)); err != nil {
		t.Fatal(err)
	}
	signed, _ := os.ReadFile(filepath.Join(dir, modules.CatalogFile))
	if c, err := modules.OpenCatalog(pub, signed); err != nil || c.Serial != 4 || len(c.Modules) != 1 || c.Modules[0].Module != "bird" {
		t.Errorf("%+v %v", c, err)
	}
}

// opened is a signer whose key was never in a file.
func opened(t *testing.T) signer {
	t.Helper()
	pub, private, err := minisign.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return signer{private, pub}
}

func TestModulesToSign(t *testing.T) {
	s, dir := opened(t), t.TempDir()
	list, signed := filepath.Join(dir, "catalog.json"), filepath.Join(dir, modules.CatalogFile)
	if err := s.modules(list, false); err == nil {
		t.Error("signed a list that is not there")
	}
	if err := s.modules(list, true); err != nil {
		t.Errorf("the check found nothing to sign: %v", err)
	}
	for _, bad := range []string{"{", "{}", `{"serial":4}`, `{"serial":0,"modules":[{"module":"bird"}]}`} {
		write(t, list, bad)
		if err := s.modules(list, true); err == nil {
			t.Errorf("signed %s", bad)
		}
	}
	if !missing(signed) {
		t.Error("a list that was refused is signed")
	}
}

// Servers know one key: what another one signs would reach them and be refused.
func TestOnlyTheKeyServersKnow(t *testing.T) {
	s := opened(t)
	if err := s.trusted(); err == nil || !strings.Contains(err.Error(), publicKey) {
		t.Errorf("a key made just now: %v", err)
	}
	trust(t, s.public)
	if err := s.trusted(); err != nil {
		t.Error(err)
	}
	known = func() (minisign.PublicKey, error) { return minisign.PublicKey{}, errors.New("unreadable") }
	if err := s.trusted(); err == nil {
		t.Error("signed without knowing the key servers know")
	}
}

// What goes wrong is said, before a password is asked for when it can be.
func TestWhatGoesWrong(t *testing.T) {
	dir := t.TempDir()
	key, file := filepath.Join(dir, "release.key"), filepath.Join(dir, "file")
	write(t, file, "x")
	t.Setenv("CAPIKIT_RELEASE_KEY", key)
	gone := errors.New("no terminal")
	noAnswer := func(string) (string, error) { return "", gone }
	onlyOne := func() asker {
		n := 0
		return func(string) (string, error) {
			if n++; n > 1 {
				return "", gone
			}
			return password, nil
		}
	}
	for _, c := range []struct {
		say  string
		args []string
		ask  asker
		want string
	}{
		{"no command", nil, say(), "use: "},
		{"no file", []string{"sign", "v1.2.3"}, say(), "use: "},
		{"an empty check", []string{"sign", "v1.2.3", file, "--"}, say(), "use: "},
		{"a check for a new key", []string{"new", "--", "true"}, say(), "use: "},
		{"not a version", []string{"sign", "latest", file}, say(), "not a release version"},
		{"no key", []string{"sign", "v1.2.3", file}, say(), "CAPIKIT_RELEASE_KEY"},
		{"no key for the modules", []string{"modules", file}, say(), "CAPIKIT_RELEASE_KEY"},
		{"no password", []string{"new"}, noAnswer, "no terminal"},
		{"no second password", []string{"new"}, onlyOne(), "no terminal"},
		{"a short password", []string{"new"}, say("short"), "too short"},
		{"two passwords", []string{"new"}, say(password, "another one"), "not the same"},
	} {
		if err := run(c.args, c.ask); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.say, err, c.want)
		}
	}
	if !missing(key) {
		t.Error("a key was made without its password")
	}
	t.Setenv("CAPIKIT_RELEASE_KEY", file)
	if err := run([]string{"sign", "v1.2.3", file}, noAnswer); !errors.Is(err, gone) {
		t.Errorf("no password to sign: %v", err)
	}
	if err := run([]string{"sign", "v1.2.3", file}, say(password)); err == nil || !strings.Contains(err.Error(), "does not open") {
		t.Errorf("a file that is not a key: %v", err)
	}
	if err := opened(t).release("v1.2.3", filepath.Join(dir, "none")); err == nil {
		t.Error("signed sums that are not there")
	}
	t.Setenv("CAPIKIT_RELEASE_KEY", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if err := run([]string{"new"}, say(password, password)); err == nil {
		t.Error("no home folder")
	}
}
