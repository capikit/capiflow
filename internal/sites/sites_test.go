package sites

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"

	"github.com/capikit/capiflow/internal/domain"
)

// apps is a store: each address with the id of its app.
type apps map[string]string

func (a apps) AppDomains(context.Context) (map[string]string, error) {
	if a == nil {
		return nil, domain.ErrUnavailable
	}
	return maps.Clone(a), nil
}

func (a apps) AppAt(_ context.Context, host string) (domain.App, error) {
	if host == "slow.example.com" {
		return domain.App{}, domain.ErrUnavailable
	}
	if id, ok := a[host]; ok {
		return domain.App{ID: id, Domain: host}, nil
	}
	return domain.App{}, domain.ErrNotFound
}

func (a apps) SetAppDomain(_ context.Context, _, id, host string) error {
	if host == "late.example.com" { // somebody was faster
		return domain.ErrDomainTaken(host)
	}
	maps.DeleteFunc(a, func(_, was string) bool { return was == id })
	if host != "" {
		a[host] = id
	}
	return nil
}

// manual is a certificate of capiflow's own (tls.cert_file).
func manual(t *testing.T, names ...string) func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "manual"}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, _ := x509.ParseCertificate(der)
	c := &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
	return func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return c, nil }
}

// noCA are certificates that nobody gives: nothing asks for one in these tests.
func noCA(t *testing.T) *Certs {
	c := NewCerts(ACMEConfig{Directory: "http://127.0.0.1:1/dir", Storage: &certmagic.FileStorage{Path: t.TempDir()}, HTTPAddr: ":80", HTTPSAddr: ":443"})
	t.Cleanup(c.cache.Stop)
	return c
}

func site(t *testing.T, st apps, p Public) *Sites {
	t.Helper()
	s := &Sites{Store: st, Log: quietLog(), Page: func(w http.ResponseWriter, r *http.Request, id string) {
		io.WriteString(w, "page of "+id+" at "+r.URL.Path)
	}, Panel: func(host string) bool { return host == "office.example.com" }}
	s.SetPublic(p)
	if err := s.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func get(h http.Handler, address string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", address, nil))
	return w
}

// At the address of an app there is that app and nothing else of the server:
// what somebody puts in an app never reaches the panel of who opens it.
func TestAnAppAnswersAtItsAddress(t *testing.T) {
	s := site(t, apps{"shop.example.com": "shop", "192.0.2.7": "odd", "office.example.com": "late"}, Public{})
	h := s.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		said := "server"
		if AtOwnAddress(r.Context()) {
			said = "server, for an app"
		}
		io.WriteString(w, said)
	}))
	for address, want := range map[string]string{
		"http://shop.example.com/":                            "page of shop at /",
		"http://SHOP.example.com.:7272/prices":                "page of shop at /prices",
		"http://shop.example.com/apps/other":                  "page of shop at /apps/other",
		"http://shop.example.com/workflows":                   "page of shop at /workflows",
		"http://shop.example.com/apps/shop":                   "server, for an app",
		"http://shop.example.com/api/v1/apps/shop/data":       "server, for an app",
		"http://shop.example.com/api/v1/media/a.png":          "server, for an app",
		"http://shop.example.com/_app/immutable/start.js":     "server, for an app",
		"http://shop.example.com/favicon.svg":                 "server, for an app",
		"http://shop.example.com/api/v1/auth/login":           "server, for an app",
		"http://shop.example.com/api/v1/apps/other/data":      "404",
		"http://shop.example.com/api/v1/apps/shopping/data":   "404",
		"http://shop.example.com/api/v1/workspaces":           "404",
		"http://shop.example.com/api/v1/auth/me":              "404",
		"http://shop.example.com/api":                         "404",
		"http://shop.example.com/api/v1/media/../users":       "404",
		"http://shop.example.com/api/v1/apps/shop/../../keys": "404",
		"http://shop.example.com/apps/shop/edit":              "302 /",
		"http://shop.example.com/apps/shop/edit/page":         "302 /",
		// The panel is not hidden by an app that has one of its names.
		"http://office.example.com/": "server",
		"http://192.0.2.7:7272/":     "server",
		"http://flow.example.com/":   "server",
	} {
		w := get(h, address)
		got := w.Body.String()
		switch w.Code {
		case http.StatusNotFound:
			got = "404"
		case http.StatusFound:
			got = "302 " + w.Header().Get("Location")
		}
		if got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}

func TestNamesOfTheServerAreNoApps(t *testing.T) {
	s := site(t, apps{}, Public{Host: "Flow.example.com."})
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{"": true, "localhost": true, "127.0.0.1": true, "[::1]": true, "192.0.2.7:7272": true, strings.ToUpper(machine): true,
		"flow.example.com": true, "office.example.com": true, "shop.example.com": false, "shop.localhost": false} {
		if got := s.IsPanel(host); got != want {
			t.Errorf("%q: %v", host, got)
		}
	}
	if s.PublicHost() != "flow.example.com" {
		t.Errorf("public host %q", s.PublicHost())
	}
}

// A certificate is asked for where people would be left without HTTPS.
func TestWhichNamesNeedACertificate(t *testing.T) {
	certs := noCA(t)
	s := site(t, apps{"shop.example.com": "a", "shop.localhost": "b", "a.covered.example": "c"}, Public{Host: "flow.example.com", Certs: certs, Cert: manual(t, "*.covered.example"), HTTPSPort: "443"})
	for host, want := range map[string]bool{"shop.example.com": true, "flow.example.com": true, "shop.localhost": false, "a.covered.example": false, "other.example.com": false} {
		if got := certs.Allowed(host); got != want {
			t.Errorf("%s: %v", host, got)
		}
	}
	// An address that is gone is no longer asked for.
	s.Store = apps{}
	if err := s.Reload(t.Context()); err != nil || certs.Allowed("shop.example.com") {
		t.Errorf("after it was let go of: %v", err)
	}
	s.Store = apps(nil)
	if err := s.Reload(t.Context()); err == nil {
		t.Error("a database that does not answer")
	}
}

// Each visitor gets the certificate of the name they ask for, and a name with
// nothing behind it gets none.
func TestWhichCertificateAVisitorGets(t *testing.T) {
	own := manual(t, "*.covered.example")
	broken := func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return nil, errors.New("no file") }
	st := apps{"a.covered.example": "a", "shop.example.com": "b"}
	for _, c := range []struct{ name, host, err string }{
		{"with both", "a.covered.example", ""},
		{"with both", "shop.example.com", "not ready yet"},
		{"with both", "b.covered.example", ""}, // capiflow's own: a wrong name there is not found
		{"with both", "evil.example.org", "nothing answers"},
		{"its own only", "a.covered.example", ""},
		{"its own only", "shop.example.com", "acme.enabled"},
		{"a file that is gone", "a.covered.example", "acme.enabled"},
	} {
		p := map[string]Public{"with both": {Certs: noCA(t), Cert: own}, "its own only": {Cert: own}, "a file that is gone": {Cert: broken}}[c.name]
		cert, err := site(t, st, p).PublicTLSConfig().GetCertificate(ecdsaHello(c.host))
		if c.err == "" && (err != nil || cert.Leaf.Subject.CommonName != "manual") || c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s, %s: %v", c.name, c.host, err)
		}
	}
}

// On the ports that face the internet only the names of the server answer,
// and what comes without HTTPS is sent there when there is a certificate.
func TestPublicListeners(t *testing.T) {
	st := apps{"shop.example.com": "a", "a.covered.example": "b", "shop.localhost": "c"}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "served "+r.Host) })
	both := Public{Host: "flow.example.com", Certs: noCA(t), HTTPPort: "80", HTTPSPort: "443"}
	other := Public{Host: "flow.example.com", Cert: manual(t, "*.covered.example"), HTTPPort: "8080", HTTPSPort: "8443"}
	for _, c := range []struct {
		name    string
		p       Public
		address string
		want    string
	}{
		{"both ports", both, "http://shop.example.com/cart?x=1", "308 https://shop.example.com/cart?x=1"},
		{"both ports", both, "http://flow.example.com/", "308 https://flow.example.com/"},
		{"both ports", both, "http://shop.localhost/", "served shop.localhost"}, // no authority signs it
		{"both ports", both, "http://evil.example.org/", "404"},
		{"both ports", both, "http://192.0.2.7/", "404"},
		{"both ports", both, "http://evil.example.org/.well-known/acme-challenge/tok", "404"},
		{"its own certificate", other, "http://a.covered.example:8080/", "308 https://a.covered.example:8443/"},
		{"its own certificate", other, "http://shop.example.com:8080/", "served shop.example.com:8080"}, // no way to HTTPS for it
		{"no HTTPS", Public{HTTPPort: "80"}, "http://shop.example.com/", "served shop.example.com"},
	} {
		s := site(t, st, c.p)
		w := get(s.PublicHTTP(next), c.address)
		got := w.Body.String()
		if w.Code == http.StatusPermanentRedirect {
			got = "308 " + w.Header().Get("Location")
		} else if w.Code == http.StatusNotFound {
			got = "404"
		}
		if got != c.want {
			t.Errorf("%s, %s: %q, want %q", c.name, c.address, got, c.want)
		}
	}
	h := site(t, st, both).PublicHTTPS(next)
	for address, want := range map[string]int{"https://shop.example.com/": 200, "https://flow.example.com/": 200, "https://evil.example.org/": 404, "https:///": 404} {
		if w := get(h, address); w.Code != want {
			t.Errorf("%s: %d", address, w.Code)
		}
	}
}

// The panel shows where an app opens, and what is missing for that.
func TestWhereAnAppOpens(t *testing.T) {
	ca := newFakeCA(t, false)
	issued := certsAt(t, ca, t.TempDir())
	refused := certsAt(t, newFakeCA(t, true), t.TempDir())
	behind, here := "https://flow.example.com", "http://192.0.2.7:7272"
	for _, c := range []struct {
		name, host, own string
		p               Public
		proxied         bool
		url, state      string
		https, says     string
	}{
		{"no address", "", here, Public{}, false, "", Off, "own", ""},
		{"on capiflow's own port", "shop.example.com", here, Public{}, false, "http://shop.example.com:7272", OK, "proxy", "In front of"},
		{"on this computer", "shop.localhost", here, Public{}, false, "http://shop.localhost:7272", OK, "proxy", ""},
		{"behind a proxy", "shop.example.com", behind, Public{HTTPPort: "80"}, true, "https://shop.example.com", OK, "proxy", "The proxy in front"},
		{"a port without HTTPS", "shop.example.com", here, Public{HTTPPort: "80"}, false, "http://shop.example.com", OK, "own", ""},
		{"a name of this computer, with ports", "shop.localhost", here, Public{HTTPPort: "8080", HTTPSPort: "8443"}, false, "http://shop.localhost:8080", OK, "own", ""},
		{"a name of this computer, with HTTPS alone", "shop.localhost", here, Public{HTTPSPort: "443"}, false, "http://shop.localhost:7272", OK, "own", ""},
		{"capiflow's own certificate", "a.covered.example", here, Public{HTTPSPort: "8443", Cert: manual(t, "*.covered.example")}, false, "https://a.covered.example:8443", OK, "own", ""},
		{"a certificate for other names", "shop.example.com", here, Public{HTTPPort: "80", HTTPSPort: "443", Cert: manual(t, "*.covered.example")}, false, "http://shop.example.com", OK, "own", "acme.enabled"},
		{"no certificate at all", "shop.example.com", here, Public{HTTPSPort: "443"}, false, "", Failed, "own", "acme.enabled"},
		{"asked for", "shop.example.com", here, Public{HTTPSPort: "443", Certs: noCA(t)}, false, "", Waiting, "own", "is being asked for"},
		{"given", "shop.example.com", here, Public{HTTPSPort: "443", Certs: issued}, false, "https://shop.example.com", OK, "own", ""},
		{"refused", "shop.example.com", here, Public{HTTPSPort: "443", Certs: refused}, false, "", Failed, "own", "refuses this name. The name has to lead"},
	} {
		s := site(t, apps{"shop.example.com": "a", "shop.localhost": "b", "a.covered.example": "c"}, c.p)
		if c.p.Certs == issued || c.p.Certs == refused {
			c.p.Certs.pass(t.Context())
		}
		own, _ := url.Parse(c.own)
		a := s.At(c.host, own, c.proxied)
		says := strings.Contains(strings.ToLower(a.Message), strings.ToLower(c.says)) && (c.says != "" || a.Message == "")
		if a.URL != c.url || a.State != c.state || a.HTTPS != c.https || a.Domain != c.host || !says {
			t.Errorf("%s: %+v", c.name, a)
		}
	}
}

// ahead is what stands in front of a server and has to know the names.
type ahead struct {
	off    bool
	leads  map[string]bool
	refuse map[string]error
	looks  int
}

func (f *ahead) On(context.Context) bool { return !f.off }

func (f *ahead) Lead(_ context.Context, host string) error {
	if err := f.refuse[host]; err != nil {
		return err
	}
	f.leads[host] = true
	return nil
}

func (f *ahead) Release(_ context.Context, host string) error {
	if err := f.refuse["-"+host]; err != nil {
		return err
	}
	delete(f.leads, host)
	return nil
}

func (f *ahead) Look(_ context.Context, host string) Address {
	f.looks++
	return Address{Domain: host, URL: "https://" + host, State: OK, HTTPS: "capibox"}
}

// What is in front hears of a name before it is kept, so that an address it
// refuses is refused to the person; one that is let go of never stops a change.
func TestAnAddressIsGivenAndTaken(t *testing.T) {
	ctx := t.Context()
	st := apps{"taken.example.com": "other"}
	s := site(t, st, Public{})
	var said bytes.Buffer
	s.Log = slog.New(slog.NewTextHandler(&said, nil))
	f := &ahead{leads: map[string]bool{}, refuse: map[string]error{
		"no.example.com":    domain.Invalid("domain", "it leads to something else"),
		"away.example.com":  errors.New("no answer"),
		"-shop.example.com": errors.New("no answer"),
	}}
	s.Front = f
	shop := domain.App{ID: "shop", WorkspaceID: "w"}
	give := func(typed, want, refusal string) {
		t.Helper()
		host, err := s.Give(ctx, shop, typed)
		if refusal != "" {
			var v *domain.ValidationError
			if err == nil || !strings.Contains(err.Error(), refusal) || (!errors.As(err, &v) || v.Field != "domain") && !errors.Is(err, domain.ErrUnavailable) {
				t.Errorf("%s: %v", typed, err)
			}
			if at, _ := st.AppAt(ctx, "late.example.com"); at.ID != "" || f.leads["late.example.com"] || f.leads["no.example.com"] {
				t.Errorf("%s: a refused address is kept: %v %v", typed, st, f.leads)
			}
			return
		}
		if err != nil || host != want {
			t.Errorf("%s: %q %v", typed, host, err)
		}
		shop.Domain = host
		if id, ok := s.App(want); want != "" && (!ok || id != "shop" || !f.leads[want]) {
			t.Errorf("%s: it does not answer (%v, in front %v)", typed, ok, f.leads)
		}
	}
	give("not a name", "", "like shop.example.com")
	give("office.example.com", "", "where people open capiflow itself")
	give("taken.example.com", "", "already the address of another app")
	give("slow.example.com", "", domain.ErrUnavailable.Error())
	give("no.example.com", "", "it leads to something else")
	give("away.example.com", "", "the capibox did not take away.example.com: no answer")
	give("late.example.com", "", "already the address of another app")
	give("https://Shop.example.com/", "shop.example.com", "")
	give("shop.example.com", "shop.example.com", "")
	if !slices.Equal(s.Hosts(), []string{"shop.example.com", "taken.example.com"}) {
		t.Errorf("the addresses: %v", s.Hosts())
	}
	// The old one stays in front, which did not answer: that is only told.
	give("store.example.com", "store.example.com", "")
	if _, ok := s.App("shop.example.com"); ok || !strings.Contains(said.String(), "shop.example.com") {
		t.Errorf("after another address: %v, said %s", ok, said.String())
	}
	give("", "", "")
	if f.leads["store.example.com"] || len(st) != 1 {
		t.Errorf("after it was taken away: %v %v", f.leads, st)
	}

	// An app that is deleted lets go of its name.
	give("store.example.com", "store.example.com", "")
	delete(st, "store.example.com")
	if err := s.Gone(ctx, "", "store.example.com"); err != nil || f.leads["store.example.com"] || len(s.Hosts()) != 1 {
		t.Errorf("deleted: %v %v %v", err, f.leads, s.Hosts())
	}

	// Another capibox in front: the first forgets the names, the second learns them.
	s.Again(ctx)
	if !f.leads["taken.example.com"] {
		t.Error("the new one was not told")
	}
	s.LetGo(ctx)
	if f.leads["taken.example.com"] {
		t.Error("the old one still leads here")
	}
	said.Reset()
	f.refuse["taken.example.com"] = errors.New("no answer")
	if s.Again(ctx); !strings.Contains(said.String(), "taken.example.com") {
		t.Error("a name that the new one refuses is told to nobody")
	}

	// With nothing in front, no one has to be told.
	f.off, f.leads = true, map[string]bool{}
	host, err := s.Give(ctx, shop, "away.example.com")
	if err != nil || host != "away.example.com" || len(f.leads) != 0 {
		t.Errorf("nothing in front: %q %v %v", host, err, f.leads)
	}
}

// The list of the apps asks what is in front now and then, and the page of an
// address asks every time.
func TestTheAddressInFrontIsAskedNowAndThen(t *testing.T) {
	s := site(t, apps{"shop.example.com": "shop"}, Public{})
	f := &ahead{leads: map[string]bool{}}
	s.Front = f
	own, _ := url.Parse("http://192.0.2.7:7272")
	for range 3 {
		if got := s.URL(t.Context(), "shop.example.com", own, false); got != "https://shop.example.com" {
			t.Fatal(got)
		}
	}
	if f.looks != 1 {
		t.Errorf("asked %d times for a list", f.looks)
	}
	if a := s.Of(t.Context(), "shop.example.com", own, false); f.looks != 2 || a.HTTPS != "capibox" {
		t.Errorf("the page: %+v, asked %d times", a, f.looks)
	}
	if a := s.Of(t.Context(), "", own, false); a.State != Off || f.looks != 2 {
		t.Errorf("no address: %+v", a)
	}
	// Without it, what this server knows counts at once.
	f.off = true
	if got := s.URL(t.Context(), "shop.example.com", own, false); got != "http://shop.example.com:7272" || f.looks != 2 {
		t.Errorf("nothing in front: %s", got)
	}
}
