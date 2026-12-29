package serverbox

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/sites"
)

// kept is the settings of the database.
type kept map[string]string

func (k kept) Setting(_ context.Context, key string) (string, error) {
	if k["broken"] != "" {
		return "", errors.New("the database does not answer")
	}
	if v, ok := k[key]; ok {
		return v, nil
	}
	return "", domain.ErrNotFound
}

func (k kept) SetSetting(_ context.Context, key, value string) error {
	k[key] = value
	return nil
}

// names are the addresses of the apps, which only note what they are told.
type names struct{ told []string }

func (n *names) LetGo(context.Context) { n.told = append(n.told, "let go") }
func (n *names) Again(context.Context) { n.told = append(n.told, "again") }

func text(s string) *string { return &s }

func field(err error) string {
	var v *domain.ValidationError
	if errors.As(err, &v) {
		return v.Field
	}
	return ""
}

func TestTheServerIsLinkedToACapibox(t *testing.T) {
	ctx := t.Context()
	srv := capiboxtest.New(t)
	srv.Answer("GET /infra/container/flow", map[string]any{"kind": "container", "name": "flow"})
	st, vault, told := kept{}, crypto.TestVault(), &names{}
	b := &Box{Store: st, Vault: vault, Names: told}

	if s := b.Status(ctx); s != (Status{State: "off"}) {
		t.Errorf("a new server: %+v", s)
	}
	if _, ok := b.Link(); ok {
		t.Error("a new server is linked")
	}
	for _, c := range []struct {
		change Change
		field  string
	}{
		{Change{}, "url"},
		{Change{URL: srv.URL}, "apiKey"},
		{Change{URL: srv.URL, Key: text("cbx_other")}, "apiKey"},
		{Change{URL: "ftp://box.example.com", Key: text(capiboxtest.Key)}, "url"},
		{Change{URL: srv.URL, Key: text(capiboxtest.Key), Workspace: text("Office")}, "workspace"},
		{Change{URL: srv.URL, Key: text(capiboxtest.Key), Container: text("other")}, "container"},
	} {
		if err := b.Save(ctx, c.change); err == nil || field(err) != c.field {
			t.Errorf("%+v: %v (field %q)", c.change, err, field(err))
		}
		if _, err := b.Test(ctx, c.change); err == nil || field(err) != c.field {
			t.Errorf("testing %+v: %v (field %q)", c.change, err, field(err))
		}
	}
	if len(st) != 0 || len(told.told) != 0 {
		t.Fatalf("a link that does not work was kept: %v %v", st, told.told)
	}

	link := Change{URL: " " + srv.URL + " ", Key: text(capiboxtest.Key), Workspace: text("Shop"), Container: text("flow")}
	if about, err := b.Test(ctx, link); err != nil || about.Version != "0.1.0" || len(st) != 0 {
		t.Fatalf("testing: %+v %v, kept %v", about, err, st)
	}
	if err := b.Save(ctx, link); err != nil {
		t.Fatal(err)
	}
	want := Status{URL: srv.URL, Workspace: "Shop", Container: "flow", HasKey: true, From: FromPanel, State: "ok", Version: "0.1.0"}
	if s := b.Status(ctx); s != want {
		t.Errorf("linked: %+v", s)
	}
	if strings.Join(told.told, ", ") != "let go, again" {
		t.Errorf("the addresses were told %v", told.told)
	}
	for _, v := range st {
		raw, err := base64.StdEncoding.DecodeString(v) // text: databases refuse other bytes in a setting
		if err != nil || !crypto.IsSealed(raw) {
			t.Errorf("kept as %.20q: %v", v, err)
		}
	}
	if l, ok := b.Link(); !ok || l.Key != capiboxtest.Key || l.URL != srv.URL || l.Workspace != "Shop" {
		t.Errorf("the link: %+v %v", l, ok)
	}

	// Another server on the same database reads it.
	if s := (&Box{Store: st, Vault: vault}).Status(ctx); s != want {
		t.Errorf("after a restart: %+v", s)
	}
	// What is left out stays; the key goes to no other address.
	told.told = nil
	if err := b.Save(ctx, Change{Container: text("")}); err != nil {
		t.Fatal(err)
	}
	if s := b.Status(ctx); s.Container != "" || s.Workspace != "Shop" || !s.HasKey || len(told.told) != 2 {
		t.Errorf("only the container: %+v, told %v", s, told.told)
	}
	if err := b.Save(ctx, Change{Key: text(capiboxtest.Key)}); err != nil || len(told.told) != 2 {
		t.Errorf("only the key: %v, told %v", err, told.told)
	}
	if err := b.Save(ctx, Change{URL: "http://127.0.0.1:1"}); field(err) != "apiKey" {
		t.Errorf("another address without a key of its own: %v", err)
	}
	if err := b.Save(ctx, Change{URL: srv.URL + "/"}); err != nil {
		t.Errorf("the same address, written another way: %v", err)
	}
	// The address is kept whole, also when http:// was left out.
	if err := b.Save(ctx, Change{URL: strings.TrimPrefix(srv.URL, "http://")}); err != nil || b.Status(ctx).URL != srv.URL {
		t.Errorf("without http://: %v, kept as %q", err, b.Status(ctx).URL)
	}

	srv.Close()
	if s := b.Status(ctx); s.State != "error" || s.Message == "" || s.URL == "" {
		t.Errorf("a capibox that is gone: %+v", s)
	}
	if err := b.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if s := b.Status(ctx); s != (Status{State: "off"}) {
		t.Errorf("after it was taken away: %+v", s)
	}
}

// A link in the settings file is changed there.
func TestALinkOfTheSettingsIsFixed(t *testing.T) {
	ctx := t.Context()
	srv := capiboxtest.New(t)
	b := &Box{Store: kept{}, Vault: crypto.TestVault(), Fixed: Settings{URL: srv.URL, Key: capiboxtest.Key}}
	if s := b.Status(ctx); s.From != FromConfig || s.State != "ok" {
		t.Errorf("%+v", s)
	}
	if err := b.Save(ctx, Change{Workspace: text("Shop")}); !errors.Is(err, ErrFixed) {
		t.Errorf("a change: %v", err)
	}
	if err := b.Clear(ctx); !errors.Is(err, ErrFixed) {
		t.Errorf("taking it away: %v", err)
	}
}

// A server that got another master key cannot read the link: it says so, and
// takes a new one.
func TestALinkThatCannotBeRead(t *testing.T) {
	ctx := t.Context()
	srv := capiboxtest.New(t)
	b := &Box{Store: kept{setting: "not sealed with this key"}, Vault: crypto.TestVault()}
	if s := b.Status(ctx); s.State != "error" || !strings.Contains(s.Message, "master key") {
		t.Errorf("%+v", s)
	}
	if _, ok := b.Link(); ok {
		t.Error("it is used all the same")
	}
	if (Front{b}).On(ctx) {
		t.Error("the addresses go through it")
	}
	if a := (Front{b}).Look(ctx, "shop.example.com"); a.State != sites.Failed || !strings.Contains(a.Message, "master key") {
		t.Errorf("%+v", a)
	}
	if err := b.Save(ctx, Change{URL: srv.URL, Key: text(capiboxtest.Key)}); err != nil {
		t.Fatal(err)
	}
	if s := b.Status(ctx); s.State != "ok" {
		t.Errorf("a new one: %+v", s)
	}
	b = &Box{Store: kept{"broken": "yes"}, Vault: crypto.TestVault()}
	if s := b.Status(ctx); s.State != "error" || !strings.Contains(s.Message, "does not answer") {
		t.Errorf("a database that does not answer: %+v", s)
	}
}

// front is a server that runs in the container flow of a capibox.
func front(t *testing.T) (Front, *capiboxtest.Server) {
	srv := capiboxtest.New(t)
	return Front{&Box{Store: kept{}, Vault: crypto.TestVault(), Fixed: Settings{URL: srv.URL, Key: capiboxtest.Key, Container: "flow"}}}, srv
}

func domainThere(to any, status map[string]any) map[string]any {
	return map[string]any{"kind": "domain", "name": "shop.example.com", "to": to, "status": status}
}

// The capibox gets a domain for each address of an app, and loses only those
// that lead here.
func TestTheCapiboxLeadsTheNames(t *testing.T) {
	ctx := t.Context()
	const host, at = "shop.example.com", "GET /infra/domain/shop.example.com"
	f, srv := front(t)
	if !f.On(ctx) {
		t.Fatal("the addresses do not go through the capibox")
	}
	srv.Answer("POST /infra/apply", map[string]any{"results": []map[string]any{{"kind": "domain", "name": host, "action": "created"}}})
	if err := f.Lead(ctx, host); err != nil {
		t.Fatal(err)
	}
	asked := srv.Asked()
	if last := asked[len(asked)-1]; last.What != "POST /infra/apply" || !strings.Contains(last.Body, `kind: domain\nname: shop.example.com\nto: flow\n`) {
		t.Errorf("asked %+v", last)
	}

	// One that already leads here needs nothing, however it is written.
	for _, to := range []any{"flow", "container/flow", map[string]any{"/": "flow"}} {
		srv.Answer(at, domainThere(to, nil))
		before := len(srv.Asked())
		if err := f.Lead(ctx, host); err != nil || len(srv.Asked()) != before+1 {
			t.Errorf("it leads here already (%v): %v, asked %v", to, err, srv.Names()[before:])
		}
	}
	// One that leads elsewhere is somebody's.
	for to, says := range map[string]any{"already leads to blog": "blog", "already leads to several places": map[string]any{"/": "flow", "/api": "blog"}} {
		srv.Answer(at, domainThere(says, nil))
		if err := f.Lead(ctx, host); field(err) != "domain" || !strings.Contains(err.Error(), to) {
			t.Errorf("it leads elsewhere: %v", err)
		}
		before := len(srv.Asked())
		if err := f.Release(ctx, host); err != nil || len(srv.Asked()) != before+1 {
			t.Errorf("a domain of others was let go of: %v %v", err, srv.Names()[before:])
		}
	}
	srv.Answer(at, map[string]any{"kind": "domain", "name": host, "redirect": "https://example.com"})
	if err := f.Lead(ctx, host); err == nil || !strings.Contains(err.Error(), "https://example.com") {
		t.Errorf("it goes on to another address: %v", err)
	}

	srv.Answer(at, domainThere("flow", nil))
	srv.Answer("DELETE /infra/domain/shop.example.com", map[string]any{})
	if err := f.Release(ctx, host); err != nil || srv.Names()[len(srv.Names())-1] != "DELETE /infra/domain/shop.example.com" {
		t.Errorf("let go of: %v, asked %v", err, srv.Names())
	}
	srv.Answer(at, capiboxtest.Refusal{Status: 404, Code: "not_found", Message: "there is no domain with this name"})
	if err := f.Release(ctx, host); err != nil {
		t.Errorf("one that is not there: %v", err)
	}

	// A capibox that is away is told as it is.
	srv.Answer(at, capiboxtest.Refusal{Status: 503, Code: "unavailable", Message: "restarting"})
	if err := f.Lead(ctx, host); err == nil || !strings.Contains(err.Error(), "restarting") {
		t.Errorf("leading: %v", err)
	}
	if err := f.Release(ctx, host); err == nil {
		t.Error("letting go of it said nothing")
	}

	// Linked to a capibox, but not running in it: nothing to lead.
	f.Fixed.Container = ""
	before := len(srv.Asked())
	if f.On(ctx) || f.Lead(ctx, host) != nil || f.Release(ctx, host) != nil || f.Look(ctx, host).State != sites.Off || len(srv.Asked()) != before {
		t.Errorf("not in a container of it: asked %v", srv.Names()[before:])
	}
}

func TestHowANameIsInTheCapibox(t *testing.T) {
	ctx := t.Context()
	const at = "GET /infra/domain/shop.example.com"
	f, srv := front(t)
	st := func(state, message string, details map[string]any) map[string]any {
		return map[string]any{"state": state, "message": message, "details": details}
	}
	for _, c := range []struct {
		name             string
		there            any
		state, url, says string
	}{
		{"it opens", domainThere("flow", st("ready", "", map[string]any{"url": "https://shop.example.com", "tls": map[string]any{"state": "issued"}})), sites.OK, "https://shop.example.com", ""},
		{"it opens without HTTPS", domainThere("flow", st("ready", "", map[string]any{"url": "http://shop.example.com:7171"})), sites.OK, "http://shop.example.com:7171", ""},
		{"the certificate is on its way", domainThere("flow", st("progressing", "", map[string]any{"tls": map[string]any{"state": "pending"}})), sites.Waiting, "", "asking for the certificate"},
		{"the certificate was refused", domainThere("flow", st("failed", "", map[string]any{"tls": map[string]any{"state": "error", "error": "the name leads elsewhere"}})), sites.Failed, "", "no certificate for this name: the name leads elsewhere"},
		{"it fails for another reason", domainThere("flow", st("failed", "the container does not answer", nil)), sites.Failed, "", "the container does not answer"},
		{"it leads elsewhere now", domainThere("blog", st("ready", "", map[string]any{"url": "https://shop.example.com"})), sites.Failed, "", "leads to blog and not to capiflow"},
		{"it leads nowhere", domainThere(nil, nil), sites.Failed, "", "leads to nothing"},
		{"somebody deleted it", capiboxtest.Refusal{Status: 404, Code: "not_found", Message: "not found"}, sites.Failed, "", "save the address again"},
		{"the capibox is away", capiboxtest.Refusal{Status: 503, Code: "unavailable", Message: "restarting"}, sites.Failed, "", "restarting"},
	} {
		srv.Answer(at, c.there)
		a := f.Look(ctx, "shop.example.com")
		if a.State != c.state || a.URL != c.url || !strings.Contains(a.Message, c.says) || (c.says == "") != (a.Message == "") || a.HTTPS != "capibox" {
			t.Errorf("%s: %+v", c.name, a)
		}
	}
}
