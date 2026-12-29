// Command release-sign makes the key that signs what servers take from
// GitHub, and signs with it: the sums of a release and the list of modules.
// It runs on the machine of the releases' owner: the private key is encrypted
// with a password and never goes to GitHub. The key is one for the whole
// family (capinfra, capibox, capiflow): ~/.config/capikit/release.key, or the
// file CAPIKIT_RELEASE_KEY names.
//
//	go run ./scripts/release-sign new     # once: the key pair
//	go run ./scripts/release-sign sign VERSION SHA256SUMS [-- CHECK...]
//	go run ./scripts/release-sign modules catalog.json [-- CHECK...]
//
// CHECK is a command that runs once the key is open and before the file is
// read: it may write it. Nothing is signed unless it succeeds, and a list of
// modules it leaves out is one there is no need to sign.
package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"

	"aead.dev/minisign"
	"golang.org/x/term"

	"github.com/capikit/capiflow/internal/modules"
	"github.com/capikit/capiflow/internal/update"
)

// publicKey is where the public half goes, to be built into the binary.
const publicKey = "internal/update/release.pub"

// known is the public key in the binary, the one servers check with; the tests
// have a key of their own.
var known = func() (minisign.PublicKey, error) { return update.PublicKey("") }

// asker asks for a password.
type asker func(label string) (string, error)

func main() {
	if err := run(os.Args[1:], ask); err != nil {
		fmt.Fprintln(os.Stderr, "release-sign:", err)
		os.Exit(1)
	}
}

func run(args []string, ask asker) error {
	path, err := keyPath()
	if err != nil {
		return err
	}
	var check []string
	whole := true // no "--" without a command after it
	if i := slices.Index(args, "--"); i >= 0 {
		args, check = args[:i], args[i+1:]
		whole = len(check) > 0
	}
	switch {
	case !whole:
	case len(args) == 1 && args[0] == "new" && check == nil:
		return newKey(path, publicKey, ask)
	case len(args) == 3 && args[0] == "sign":
		if !update.Valid(args[1]) {
			return fmt.Errorf("%q is not a release version", args[1])
		}
		s, err := open(path, check, ask)
		if err != nil {
			return err
		}
		return s.release(args[1], args[2])
	case len(args) == 2 && args[0] == "modules":
		s, err := open(path, check, ask)
		if err != nil {
			return err
		}
		return s.modules(args[1], len(check) > 0)
	}
	return errors.New("use: release-sign new | release-sign sign VERSION SHA256SUMS [-- CHECK...] | release-sign modules catalog.json [-- CHECK...]")
}

// keyPath is where the private key is.
func keyPath() (string, error) {
	if path := os.Getenv("CAPIKIT_RELEASE_KEY"); path != "" {
		return path, nil
	}
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "capikit", "release.key"), err
}

func ask(label string) (string, error) {
	fmt.Fprint(os.Stderr, label+": ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return string(b), err
}

func newKey(path, public string, ask asker) error {
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists already: servers trust the key they have, so a new one is only for a lost or stolen key (move the old file away first)", path)
	}
	password, err := ask("Password for the new key (at least 12 characters)")
	if err != nil {
		return err
	}
	if len(password) < 12 {
		return errors.New("the password is too short")
	}
	if again, err := ask("The same password again"); err != nil {
		return err
	} else if again != password {
		return errors.New("the passwords are not the same")
	}
	pub, priv, err := minisign.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	sealed, err := minisign.EncryptKey(password, priv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, append(sealed, '\n'), 0o600); err != nil {
		return err
	}
	text, err := pub.MarshalText()
	if err != nil {
		return err
	}
	if err := os.WriteFile(public, append(text, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("Private key: %s (keep a copy somewhere safe, with its password)\nPublic key:  %s\n", path, public)
	return nil
}

// signer is the key once it is open, with its public half.
type signer struct {
	private minisign.PrivateKey
	public  minisign.PublicKey
}

// open asks for the password first: the check that follows takes a while, and
// whoever signs need not wait for it. The check never sees the password or the
// key.
func open(path string, check []string, ask asker) (signer, error) {
	if _, err := os.Stat(path); err != nil {
		return signer{}, fmt.Errorf("there is no key to sign with (CAPIKIT_RELEASE_KEY says where it is, when it is not there): %w", err)
	}
	password, err := ask("Password of the release key")
	if err != nil {
		return signer{}, err
	}
	private, err := minisign.PrivateKeyFromFile(password, path)
	if err != nil {
		return signer{}, fmt.Errorf("the key does not open: %w", err)
	}
	public, _ := private.Public().(minisign.PublicKey)
	s := signer{private, public}
	if err := s.trusted(); err != nil {
		return signer{}, err
	}
	if len(check) == 0 {
		return s, nil
	}
	fmt.Println("The key is open: there is nothing else to type.")
	cmd := exec.Command(check[0], check[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return signer{}, fmt.Errorf("not signed, the check failed: %w", err)
	}
	return s, nil
}

// trusted says whether servers, which know one key, take what this one signs.
func (s signer) trusted() error {
	k, err := known()
	if err != nil {
		return err
	}
	if !s.public.Equal(k) {
		return fmt.Errorf("this is not the key servers know (%s): they would refuse what it signs", publicKey)
	}
	return nil
}

// release signs the sums of a version's files, next to them.
func (s signer) release(version, sumsFile string) error {
	sums, err := os.ReadFile(sumsFile)
	if err != nil {
		return err
	}
	sig := minisign.SignWithComments(s.private, sums, update.SignedAs(version), "signature of capiflow's "+filepath.Base(sumsFile))
	if err := update.VerifySums(s.public, version, sums, sig); err != nil {
		return err
	}
	out := filepath.Join(filepath.Dir(sumsFile), update.SignatureFile)
	if err := os.WriteFile(out, sig, 0o644); err != nil {
		return err
	}
	fmt.Println("Signed:", out)
	return nil
}

// modules signs a list that scripts/modules packed, next to it. A check that
// leaves no list said why there is nothing to sign.
func (s signer) modules(listFile string, checked bool) error {
	b, err := os.ReadFile(listFile)
	if checked && errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var c modules.Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return fmt.Errorf("%s: %w", listFile, err)
	}
	if c.Serial < 1 || len(c.Modules) == 0 {
		return fmt.Errorf("%s holds no modules", listFile)
	}
	signed, err := c.Sign(s.private)
	if err != nil {
		return err
	}
	if _, err := modules.OpenCatalog(s.public, signed); err != nil {
		return err
	}
	out := filepath.Join(filepath.Dir(listFile), modules.CatalogFile)
	if err := os.WriteFile(out, signed, 0o644); err != nil {
		return err
	}
	fmt.Printf("Signed: list %d, %d modules\n", c.Serial, len(c.Modules))
	return nil
}
