// Package serverbox keeps the capibox the whole server is linked to: where
// the code of other languages runs when a workspace has no capibox of its
// own, and, when capiflow itself is a container of it, what gives the apps
// their addresses and HTTPS.
package serverbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/domain"
)

// Settings are how the server is linked.
type Settings struct {
	URL       string `json:"url"`
	Key       string `json:"key"` // an API key of the capibox
	Workspace string `json:"workspace,omitempty"`
	// Container is capiflow's own container there, when it runs in one: the
	// domains of the apps lead to it. Empty: the capibox only runs code.
	Container string `json:"container,omitempty"`
}

func (s Settings) link() capibox.Link {
	return capibox.Link{URL: s.URL, Key: s.Key, Workspace: s.Workspace}
}

// Where the link comes from.
const (
	FromPanel  = "panel"
	FromConfig = "config"
)

// ErrFixed refuses a change of a link that the settings file gives.
var ErrFixed = errors.New("the capibox of this server is in its settings (capibox.url): change it there and restart")

// setting is where the store keeps the link, sealed; scope is the key of the
// vault it is sealed with, apart from every workspace's.
const (
	setting = "server.capibox"
	scope   = "system:capibox"
)

// Store is what the box needs of the database.
type Store interface {
	Setting(ctx context.Context, key string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Vault seals the key of the capibox.
type Vault interface {
	Encrypt(ctx context.Context, ws string, plain []byte) ([]byte, error)
	Decrypt(ctx context.Context, ws string, data []byte) ([]byte, error)
}

// Box is the capibox of the server.
type Box struct {
	Store Store
	Vault Vault
	// Fixed comes from the settings and wins when it has an address.
	Fixed Settings
	// Names are the addresses of the apps, which move with the link.
	Names interface {
		LetGo(ctx context.Context)
		Again(ctx context.Context)
	}

	mu    sync.Mutex
	saved *Settings // nil until read
}

// client asks the capibox: the administrator gave its address, so it is
// reached wherever it is. It has no limit of time of its own.
var client = &http.Client{}

// now gives the settings in force and where they come from ("" when there
// are none).
func (b *Box) now(ctx context.Context) (Settings, string, error) {
	if b.Fixed.URL != "" {
		return b.Fixed, FromConfig, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.saved == nil {
		set, err := b.read(ctx)
		if err != nil {
			return Settings{}, "", err
		}
		b.saved = &set
	}
	if b.saved.URL == "" {
		return Settings{}, "", nil
	}
	return *b.saved, FromPanel, nil
}

func (b *Box) read(ctx context.Context) (Settings, error) {
	var set Settings
	sealed, err := b.Store.Setting(ctx, setting)
	if errors.Is(err, domain.ErrNotFound) || err == nil && sealed == "" {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err == nil {
		raw, err = b.Vault.Decrypt(ctx, scope, raw)
	}
	if err != nil {
		return set, errors.New("the link to the capibox cannot be read with this master key: make it again in Settings > Server")
	}
	return set, json.Unmarshal(raw, &set)
}

func (b *Box) write(ctx context.Context, set Settings) error {
	kept := ""
	if set.URL != "" {
		raw, err := json.Marshal(set)
		if err != nil {
			return err
		}
		sealed, err := b.Vault.Encrypt(ctx, scope, raw)
		if err != nil {
			return err
		}
		kept = base64.StdEncoding.EncodeToString(sealed) // a setting is text
	}
	if err := b.Store.SetSetting(ctx, setting, kept); err != nil {
		return err
	}
	b.mu.Lock()
	b.saved = &set
	b.mu.Unlock()
	return nil
}

// Link is what opens the capibox, false when the server is linked to none.
func (b *Box) Link() (capibox.Link, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	set, from, err := b.now(ctx)
	return set.link(), err == nil && from != ""
}

// Change is what the panel sends: nil keeps what there is.
type Change struct {
	URL       string  `json:"url"`
	Key       *string `json:"apiKey"`
	Workspace *string `json:"workspace"`
	Container *string `json:"container"`
}

// with puts a change over the settings there are. The key goes only to the
// address it was given for: a new address needs its own.
func (c Change) with(have Settings) (Settings, error) {
	set := have
	if u := strings.TrimSpace(c.URL); u != "" {
		if have.URL != "" && !capibox.SameAddress(u, have.URL) {
			set.Key = ""
		}
		set.URL = u
	}
	for from, to := range map[*string]*string{c.Key: &set.Key, c.Workspace: &set.Workspace, c.Container: &set.Container} {
		if from != nil {
			*to = strings.TrimSpace(*from)
		}
	}
	if set.URL == "" {
		return set, domain.Invalid("url", "write the address of the capibox, like http://192.0.2.10:7171")
	}
	if set.Key == "" {
		return set, domain.Invalid("apiKey", "write an API key of this capibox: Settings > My account > API keys, there")
	}
	return set, nil
}

// Test tries a link without keeping it.
func (b *Box) Test(ctx context.Context, c Change) (capibox.About, error) {
	have, _, err := b.now(ctx)
	if err != nil {
		have = Settings{}
	}
	set, err := c.with(have)
	if err != nil {
		return capibox.About{}, err
	}
	return check(ctx, set)
}

func check(ctx context.Context, set Settings) (capibox.About, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	box, err := capibox.New(set.link(), client)
	if err != nil {
		return capibox.About{}, domain.Invalid("url", err.Error())
	}
	about, err := box.Check(ctx)
	if err != nil {
		return about, domain.Invalid(at(err), err.Error())
	}
	if set.Container != "" {
		if _, err := box.Get(ctx, "container", set.Container); err != nil {
			return about, domain.Invalid("container", err.Error())
		}
	}
	return about, nil
}

// at is the field that has to change after an answer.
func at(err error) string {
	var e *capibox.Error
	switch {
	case errors.Is(err, capibox.ErrWorkspace):
		return "workspace"
	case errors.As(err, &e) && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden):
		return "apiKey"
	}
	return "url"
}

// Save links the server to a capibox that answers.
func (b *Box) Save(ctx context.Context, c Change) error {
	have, from, err := b.now(ctx)
	if from == FromConfig {
		return ErrFixed
	}
	if err != nil {
		have = Settings{}
	}
	set, err := c.with(have)
	if err != nil {
		return err
	}
	if _, err := check(ctx, set); err != nil {
		return err
	}
	// The panel makes links of it, so it is kept whole.
	if set.URL, err = capibox.Address(set.URL); err != nil {
		return err
	}
	return b.move(ctx, have, set)
}

// move changes the link. The addresses of the apps leave the container they
// led to and go to the new one.
func (b *Box) move(ctx context.Context, from, to Settings) error {
	moves := b.Names != nil && (from.Container != to.Container || !capibox.SameAddress(from.URL, to.URL) || from.Workspace != to.Workspace)
	if moves {
		b.Names.LetGo(ctx)
	}
	err := b.write(ctx, to)
	if moves {
		b.Names.Again(ctx)
	}
	return err
}

// Clear ends the link.
func (b *Box) Clear(ctx context.Context) error {
	if b.Fixed.URL != "" {
		return ErrFixed
	}
	have, _, err := b.now(ctx)
	if err != nil {
		have = Settings{}
	}
	return b.move(ctx, have, Settings{})
}

// Status is how the link is.
type Status struct {
	URL       string `json:"url"`
	Workspace string `json:"workspace"`
	Container string `json:"container"`
	HasKey    bool   `json:"hasKey"`
	From      string `json:"from"`  // panel, config or "" (no link)
	State     string `json:"state"` // ok, error or off
	Version   string `json:"version,omitempty"`
	Message   string `json:"message,omitempty"`
}

// Status asks the capibox how it is.
func (b *Box) Status(ctx context.Context) Status {
	set, from, err := b.now(ctx)
	out := Status{URL: set.URL, Workspace: set.Workspace, Container: set.Container, HasKey: set.Key != "", From: from, State: "off"}
	switch {
	case err != nil:
		out.State, out.Message = "error", err.Error()
	case from != "":
		about, err := check(ctx, set)
		out.State, out.Version = "ok", about.Version
		if err != nil {
			out.State, out.Message = "error", err.Error()
		}
	}
	return out
}
