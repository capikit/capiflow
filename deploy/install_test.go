package deploy

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"aead.dev/minisign"

	"github.com/capikit/capiflow/internal/config"
	"github.com/capikit/capiflow/internal/update"
)

func TestInstallerCarriesTheReleaseKey(t *testing.T) {
	script, err := os.ReadFile("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	k, err := update.Program.PublicKey("")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "CAPIFLOW_PUBLIC_KEY:-"+k.String()+"}") {
		t.Error("install.sh and internal/update/release.pub have different keys")
	}
}

// The installer takes a release only with its owner's signature for that
// version.
func TestInstallerChecksWhoSigned(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() == 0 {
		t.Skip("installs in a home folder, on Linux")
	}
	if out, _ := exec.Command("openssl", "pkeyutl", "-help").CombinedOutput(); !strings.Contains(string(out), "-rawin") {
		if os.Getenv("CI") != "" {
			t.Fatal("openssl 3 is needed")
		}
		t.Skip("no openssl 3")
	}
	newKey := func() (minisign.PublicKey, minisign.PrivateKey) {
		pub, priv, err := minisign.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return pub, priv
	}
	pub, priv := newKey()
	_, stranger := newKey()
	binary := []byte("#!/bin/sh\necho v1.2.3\n")
	sums := []byte(fmt.Sprintf("%x  capiflow_linux_amd64\n%x  capiflow_linux_arm64\n", sha256.Sum256(binary), sha256.Sum256(binary)))
	sign := func(k minisign.PrivateKey, comment string) []byte {
		return minisign.SignWithComments(k, sums, comment, "")
	}
	good := sign(priv, "capiflow v1.2.3")
	for _, c := range []struct {
		name      string
		signature []byte
		sums      []byte
		args      []string
		want      string // "" installs
	}{
		{"signed", good, sums, []string{"--version", "v1.2.3"}, ""},
		{"signed, the latest", good, sums, nil, ""},
		{"not signed", nil, sums, nil, "is not signed"},
		{"not signed, on request", nil, sums, []string{"--skip-signature"}, ""},
		{"another key", sign(stranger, "capiflow v1.2.3"), sums, nil, "not from capiflow's key"},
		{"another version", sign(priv, "capiflow v1.2.2"), sums, []string{"--version", "v1.2.3"}, "another release"},
		{"the list of modules", sign(priv, "capiflow modules 3"), sums, nil, "another release"},
		{"a sister's release", sign(priv, "capiops v1.2.3"), sums, []string{"--version", "v1.2.3"}, "another release"},
		{"a comment that was changed", []byte(strings.Replace(string(good), "v1.2.3", "v1.2.4", 1)), sums, nil, "not from capiflow's key"},
		{"other sums", good, append([]byte("\n"), sums...), nil, "not from capiflow's key"},
		{"not a signature", []byte("hello\n"), sums, nil, "not from capiflow's key"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b []byte
				switch file := filepath.Base(r.URL.Path); {
				case file == "SHA256SUMS":
					b = c.sums
				case file == "SHA256SUMS.minisig":
					b = c.signature
				case strings.HasPrefix(file, "capiflow_linux_"):
					b = binary
				}
				if b == nil {
					http.NotFound(w, r)
					return
				}
				_, _ = w.Write(b)
			}))
			defer srv.Close()
			home := t.TempDir()
			// From standard input, as "curl | sh" gives it.
			script, err := os.Open("install.sh")
			if err != nil {
				t.Fatal(err)
			}
			defer script.Close()
			cmd := exec.Command("sh", append([]string{"-s", "--"}, c.args...)...)
			cmd.Dir, cmd.Stdin = home, script
			cmd.Env = append(os.Environ(), "HOME="+home, "TMPDIR="+t.TempDir(), "CAPIFLOW_DOWNLOAD_URL="+srv.URL, "CAPIFLOW_PUBLIC_KEY="+pub.String())
			out, err := cmd.CombinedOutput()
			_, missing := os.Stat(filepath.Join(home, ".capiflow/bin/capiflow"))
			if c.want == "" && (err != nil || missing != nil) || c.want != "" && (err == nil || missing == nil || !strings.Contains(string(out), c.want)) {
				t.Errorf("want %q: %v, %v\n%s", c.want, err, missing, out)
			}
		})
	}
}

// Before the first signed release the installer says that there is none, and
// where they will be. Any other trouble keeps its own words.
func TestInstallerWithNoRelease(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() == 0 {
		t.Skip("installs in a home folder, on Linux")
	}
	const none, failed = "there is no signed release of capiflow yet", "could not download"
	for _, c := range []struct {
		name, want, not string
		there           []string // what the site has
		args            []string
	}{
		{"none yet", none, "404", []string{"/releases"}, nil},
		{"a version that is not there", failed, none, []string{"/releases"}, []string{"--version", "v9.9.9"}},
		{"no such repository", failed, none, nil, nil},
		{"a release without this file", failed, none, []string{"/releases", "/releases/latest/download/SHA256SUMS"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for _, path := range c.there {
					if r.URL.Path == "/capikit/capiflow"+path {
						return
					}
				}
				http.NotFound(w, r)
			}))
			defer srv.Close()
			script, err := os.Open("install.sh")
			if err != nil {
				t.Fatal(err)
			}
			defer script.Close()
			home := t.TempDir()
			cmd := exec.Command("sh", append([]string{"-s", "--"}, c.args...)...)
			cmd.Dir, cmd.Stdin = home, script
			cmd.Env = append(os.Environ(), "HOME="+home, "TMPDIR="+t.TempDir(), "CAPIFLOW_DOWNLOAD_URL="+srv.URL)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), c.want) || strings.Contains(string(out), c.not) {
				t.Errorf("want %q and not %q: %v\n%s", c.want, c.not, err, out)
			}
			if c.want == none && !strings.Contains(string(out), srv.URL+"/capikit/capiflow/releases\n") {
				t.Errorf("it does not say where they will be:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(home, ".capiflow")); err == nil {
				t.Error("it left something behind")
			}
		})
	}
}

// Installing puts the binary and its link in place, a newer one takes its
// place, and uninstalling leaves only what the person's own server keeps.
func TestInstallUpgradeUninstall(t *testing.T) {
	if runtime.GOOS != "linux" || os.Getuid() == 0 {
		t.Skip("installs in a home folder, on Linux")
	}
	builds, home := t.TempDir(), t.TempDir()
	bin, link := filepath.Join(home, ".capiflow/bin/capiflow"), filepath.Join(home, ".local/bin/capiflow")
	run := func(want string, args ...string) {
		t.Helper()
		cmd := exec.Command("sh", append([]string{"install.sh"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home)
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), want) {
			t.Fatalf("%v: %v, want %q\n%s", args, err, want, out)
		}
	}
	for _, c := range []struct{ version, says string }{
		{"v1.2.3", "Installing capiflow v1.2.3 at " + bin},
		{"v1.2.3", "v1.2.3 is already installed"},
		{"v1.2.4", "(replacing v1.2.3)"},
	} {
		build := filepath.Join(builds, c.version)
		if err := os.WriteFile(build, []byte("#!/bin/sh\necho "+c.version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		run(c.says, "--binary", build)
		for _, path := range []string{bin, link} {
			if out, err := exec.Command(path, "version").Output(); err != nil || string(out) != c.version+"\n" {
				t.Fatalf("%s after installing %s: %q %v", path, c.version, out, err)
			}
		}
	}
	data := filepath.Join(home, ".capiflow/data")
	if err := os.Mkdir(data, 0o700); err != nil {
		t.Fatal(err)
	}
	run("Removed capiflow", "--uninstall")
	for _, path := range []string{bin, link} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there: %v", path, err)
		}
	}
	if _, err := os.Stat(data); err != nil {
		t.Errorf("the data went with the program: %v", err)
	}
}

// What the installer says of the service is what the program does.
func TestInstallerHelp(t *testing.T) {
	out, err := exec.Command("sh", "install.sh", "--help").CombinedOutput()
	if port := config.New().GetString("port"); err != nil || !strings.Contains(string(out), "(default "+port+")") {
		t.Errorf("port %s: %v\n%s", port, err, out)
	}
	if out, err := exec.Command("sh", "install.sh", "--purge").CombinedOutput(); err == nil || !strings.Contains(string(out), "unknown option --purge") {
		t.Errorf("an option there is not: %v\n%s", err, out)
	}
}
