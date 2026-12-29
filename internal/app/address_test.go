package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/config"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/sites"
)

// inMemory keeps settings while a test runs.
type inMemory map[string]string

func (m inMemory) Setting(_ context.Context, key string) (string, error) {
	if v, ok := m[key]; ok {
		return v, nil
	}
	return "", domain.ErrNotFound
}

func (m inMemory) SetSetting(_ context.Context, key, value string) error {
	if value == "http://refused.lan" {
		return domain.ErrUnavailable
	}
	m[key] = value
	return nil
}

func addressApp(cfg config.Config) *App {
	log := slog.New(slog.DiscardHandler)
	a := &App{Cfg: &cfg, Log: log, Vault: crypto.TestVault(), Sites: &sites.Sites{Log: log}}
	a.Sites.Panel = a.panelAt
	a.reached.st, a.reached.log, a.reached.apps = inMemory{}, log, func(host string) bool { return host == "shop.example.com" }
	a.openSites(nil)
	return a
}

func TestLinksNameTheAddressInUse(t *testing.T) {
	for _, c := range []struct {
		name string
		cfg  config.Config
		want string
	}{
		{"nothing set up", config.Config{Address: "127.0.0.1", Port: "7272"}, "http://127.0.0.1:7272"},
		{"open on the network", config.Config{Address: "0.0.0.0", Port: "7272"}, "http://localhost:7272"},
		{"a certificate of its own", config.Config{Port: "8443", TLSCertFile: "x"}, "https://localhost:8443"},
		{"a name on the internet", config.Config{Address: "127.0.0.1", Port: "7272", HTTPSAddr: ":443", PublicHost: "Flow.example.com"}, "https://flow.example.com"},
	} {
		if got := addressApp(c.cfg).publicURL(); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
}

// A server nobody gave a name to writes its links with the address its
// administrator opens the panel at.
func TestLinksNameTheAddressOfTheAdministrator(t *testing.T) {
	a := addressApp(config.Config{Address: "0.0.0.0", Port: "7272"})
	says := func(when, want string) {
		t.Helper()
		if got := a.publicURL(); got != want {
			t.Errorf("%s: %s, want %s", when, got, want)
		}
	}
	for _, own := range []string{"http://localhost:7272", "http://127.0.0.1:7272", "http://[::1]:7272", "https://shop.example.com", "http://refused.lan", "://", ""} {
		a.reached.note(own)
		says(own, "http://localhost:7272")
	}
	if a.Sites.IsPanel("flow.example.com") {
		t.Error("a name nobody opens the panel at is the panel's")
	}
	a.reached.note("http://flow.example.com:7272")
	says("the address an administrator uses", "http://flow.example.com:7272")
	if !a.Sites.IsPanel("flow.example.com") || !a.Sites.IsPanel("FLOW.example.com:7272") {
		t.Error("an app may take the name the panel is opened at")
	}
	a.reached.note("http://flow.example.com:7272")
	a.reached.note("http://192.0.2.7:7272")
	says("another one at the same time", "http://flow.example.com:7272")
	a.reached.used = time.Now().Add(-time.Hour)
	a.reached.note("http://192.0.2.7:7272")
	says("another one an hour later", "http://192.0.2.7:7272")
	a.reached.read, a.reached.base = false, ""
	says("after a restart", "http://192.0.2.7:7272")
	// The name in the settings wins.
	a.Cfg.PublicHost = "flow.example.org"
	a.openSites(nil)
	says("the name of the settings", "https://flow.example.org")
}

// A copy of a server keeps the addresses of the apps and asks for no
// certificate of theirs: the names lead to the real one.
func TestAPausedCopyAsksForNoCertificates(t *testing.T) {
	for _, paused := range []bool{false, true} {
		a := addressApp(config.Config{DataDir: t.TempDir(), HTTPSAddr: ":443", ACMEEnabled: true, Paused: paused})
		if certs := a.openSites(nil); (certs == nil) != paused {
			t.Errorf("paused %v: %v", paused, certs)
		}
	}
	if certs := addressApp(config.Config{DataDir: t.TempDir(), HTTPSAddr: ":443"}).openSites(nil); certs != nil {
		t.Error("certificates are asked for without acme.enabled")
	}
}
