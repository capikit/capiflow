// Package sites answers at the addresses that apps have of their own, such as
// shop.example.com: which app a name leads to, the public ports 80 and 443
// for a server that faces the internet by itself, and their HTTPS. A server
// behind a proxy, or in a container of a capibox, gets these requests at its
// own port and answers them the same way.
package sites

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/mholt/acmez/v3"

	"github.com/capikit/capiflow/internal/domain"
)

// Store keeps the addresses with the apps.
type Store interface {
	// AppDomains are the addresses, each with the id of its app.
	AppDomains(ctx context.Context) (map[string]string, error)
	AppAt(ctx context.Context, host string) (domain.App, error)
	SetAppDomain(ctx context.Context, ws, id, host string) error
}

// Front is what stands in front of this server and has to know the names: the
// capibox that capiflow is a container of.
type Front interface {
	On(ctx context.Context) bool
	// Lead makes a name lead here, and Release takes it away.
	Lead(ctx context.Context, host string) error
	Release(ctx context.Context, host string) error
	// Look says how a name is there.
	Look(ctx context.Context, host string) Address
}

// Sites knows the addresses of the apps.
type Sites struct {
	Store Store
	Front Front // nil: nothing in front has to know the names
	Log   *slog.Logger
	// Page answers with the page of an app.
	Page func(w http.ResponseWriter, r *http.Request, appID string)
	// Panel says whether people open the panel at a name besides those the
	// package knows (OwnHost and the public host): it is never an app's.
	Panel func(host string) bool

	mu     sync.RWMutex
	apps   map[string]string
	pub    Public
	looked map[string]looked // what the front said, for a moment
}

// Public are the listeners that face the internet, when the server has them.
type Public struct {
	// Host is capiflow's own name there; empty keeps its pages off them.
	Host string
	// Cert serves capiflow's own certificate (tls.cert_file); nil without one.
	Cert func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	// Certs asks for a certificate for each address; nil when that is off.
	Certs *Certs
	// The ports they listen on; empty: none.
	HTTPPort, HTTPSPort string
}

// SetPublic says which public listeners there are. Call it before Reload.
func (s *Sites) SetPublic(p Public) {
	p.Host = normHost(p.Host)
	s.mu.Lock()
	s.pub = p
	s.mu.Unlock()
}

// Reload reads the addresses again; a change of one counts at once.
func (s *Sites) Reload(ctx context.Context) error {
	apps, err := s.Store.AppDomains(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.apps = apps
	certs := s.pub.Certs
	hosts := s.certHosts()
	s.mu.Unlock()
	if certs != nil {
		certs.SetHosts(hosts)
	}
	return nil
}

// certHosts are the names to ask a certificate for. Called with s.mu held.
func (s *Sites) certHosts() []string {
	var out []string
	add := func(h string) {
		if h != "" && !domain.OnlyHere(h) && !s.covered(h) {
			out = append(out, h)
		}
	}
	add(s.pub.Host)
	for h := range s.apps {
		add(h)
	}
	return out
}

// covered reports whether capiflow's own certificate is valid for host; it is
// then used, and none is asked for. Called with s.mu held.
func (s *Sites) covered(host string) bool {
	leaf := s.ownLeaf()
	return leaf != nil && leaf.VerifyHostname(host) == nil
}

func (s *Sites) ownLeaf() *x509.Certificate {
	if s.pub.Cert == nil {
		return nil
	}
	c, err := s.pub.Cert(&tls.ClientHelloInfo{})
	if err != nil || c == nil {
		return nil
	}
	return c.Leaf
}

// PublicHost is capiflow's own name on the public listeners, "" without one.
func (s *Sites) PublicHost() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.pub.Host
}

// IsPanel reports whether the panel answers at a host: the number of a
// machine, localhost, this machine's name, the public host or one people open
// the panel at. No app may have it as an address: who opened it would be
// signing in to somebody's app.
func (s *Sites) IsPanel(host string) bool {
	host = normHost(host)
	return OwnHost(host) || host == s.PublicHost() || (s.Panel != nil && s.Panel(host))
}

// OwnHost reports whether a host names a machine and not a site.
func OwnHost(host string) bool {
	host = normHost(strings.Trim(host, "[]"))
	if host == "" || host == "localhost" {
		return true
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	name, err := os.Hostname()
	return err == nil && name != "" && host == strings.ToLower(name)
}

// App is the app that answers at a host, false when none does.
func (s *Sites) App(host string) (id string, ok bool) {
	host = normHost(host)
	s.mu.RLock()
	id, ok = s.apps[host]
	s.mu.RUnlock()
	return id, ok && !s.IsPanel(host)
}

type ownAddress struct{}

// AtOwnAddress reports whether a request came through the address of its own
// that an app has, and not through /apps/<id> of capiflow.
func AtOwnAddress(ctx context.Context) bool { return ctx.Value(ownAddress{}) != nil }

// Wrap serves the apps at their own addresses and leaves the rest to next,
// the server itself.
func (s *Sites) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := s.App(r.Host)
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		s.serve(w, r.WithContext(context.WithValue(r.Context(), ownAddress{}, true)), id, next)
	})
}

// serve shows an app at its own address: its data, its pictures and signing
// in, answered by the server, and its page at any other address. Nothing else
// of the server is there, so what an app can do in a browser never reaches
// the panel or the API of the person who has it open.
func (s *Sites) serve(w http.ResponseWriter, r *http.Request, id string, next http.Handler) {
	p := r.URL.Path
	page := "/apps/" + id + "/" // the panel's address of the app works here too
	switch {
	case strings.Contains(p+"/", "/../"):
		http.NotFound(w, r)
	case strings.HasPrefix(p+"/", page+"edit/"):
		// The editor is part of the panel, which is not here.
		http.Redirect(w, r, "/", http.StatusFound)
	case strings.HasPrefix(p+"/", page), strings.HasPrefix(p+"/", "/api/v1/apps/"+id+"/"), strings.HasPrefix(p, "/api/v1/media/"),
		strings.HasPrefix(p, "/_app/"), p == "/favicon.svg", p == "/api/v1/auth/login", p == "/api/v1/auth/logout":
		next.ServeHTTP(w, r)
	case p == "/api" || strings.HasPrefix(p, "/api/"):
		http.NotFound(w, r)
	default:
		s.Page(w, r, id)
	}
}

// known reports whether a name has something at the public listeners.
func (s *Sites) known(host string) bool {
	host = normHost(host)
	if host == "" {
		return false
	}
	if host == s.PublicHost() {
		return true
	}
	_, ok := s.App(host)
	return ok
}

// PublicHTTPS serves the public HTTPS listener: the apps at their addresses
// and capiflow at its public host. Any other name is not found, so that the
// panel shows up nowhere it was not put.
func (s *Sites) PublicHTTPS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.known(r.Host) {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// PublicHTTP serves the public HTTP listener: the questions of the authority
// that gives the certificates, and the way to HTTPS. Without HTTPS for a
// name, it answers there itself.
func (s *Sites) PublicHTTP(next http.Handler) http.Handler {
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := normHost(r.Host)
		if !s.known(host) {
			http.NotFound(w, r)
			return
		}
		s.mu.RLock()
		port := s.pub.HTTPSPort
		secure := port != "" && !domain.OnlyHere(host) && (s.pub.Certs != nil || s.covered(host))
		s.mu.RUnlock()
		if !secure {
			next.ServeHTTP(w, r)
			return
		}
		// 308 keeps the method and the body: a form that is sent stays one.
		http.Redirect(w, r, "https://"+withPort(host, "https", port)+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.pub.Certs == nil {
		return serve
	}
	return s.pub.Certs.HTTPHandler(serve)
}

// PublicTLSConfig is the TLS configuration of the public HTTPS listener. It
// offers the protocol by which the authority checks a name on port 443 alone.
func (s *Sites) PublicTLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.certificate,
		NextProtos: []string{"h2", "http/1.1", acmez.ACMETLS1Protocol}}
}

// certificate picks the certificate for a visitor. A name that is neither an
// app's nor capiflow's gets none.
func (s *Sites) certificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := normHost(hello.ServerName)
	known := s.known(host)
	s.mu.RLock()
	p, covered := s.pub, s.covered(host)
	s.mu.RUnlock()
	switch {
	case p.Certs != nil && (isChallenge(hello) || known && !covered):
		return p.Certs.GetCertificate(hello)
	case p.Cert != nil && covered:
		return p.Cert(hello)
	case !known:
		return nil, errors.New("nothing answers at this name")
	}
	return nil, errors.New("no certificate for this name: set acme.enabled or tls.cert_file")
}

func withPort(host, scheme, port string) string {
	if port == "" || scheme == "https" && port == "443" || scheme == "http" && port == "80" {
		return host
	}
	return net.JoinHostPort(host, port)
}

// How an address is.
const (
	OK      = "ok"
	Waiting = "waiting"
	Failed  = "error"
	Off     = "off"
)

// Address is where an app opens at its own address, and whether it does.
type Address struct {
	Domain string `json:"domain"`
	// URL is what people are given, with no slash at its end; "" while
	// nobody can open it.
	URL     string `json:"url"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"` // what is wrong or missing, and what to do
	// HTTPS is who does it: own (this server), capibox (the one it runs on)
	// or proxy (whatever is in front of this server).
	HTTPS string `json:"https"`
}

// At says how the address of an app is. own is where capiflow itself was
// reached (http://192.0.2.7:7272): without public listeners the apps answer
// at the same port, and behind a proxy that does the HTTPS (proxied) they
// come through it too.
func (s *Sites) At(host string, own *url.URL, proxied bool) Address {
	host = normHost(host)
	if host == "" {
		return Address{State: Off, HTTPS: "own"}
	}
	s.mu.RLock()
	p, covered := s.pub, s.covered(host)
	s.mu.RUnlock()
	a := Address{Domain: host, State: OK, HTTPS: "own"}
	open := func(scheme, port string) Address {
		a.URL = scheme + "://" + withPort(host, scheme, port)
		return a
	}
	switch {
	case proxied, p.HTTPPort == "" && p.HTTPSPort == "":
		a.HTTPS = "proxy"
		if !domain.OnlyHere(host) {
			a.Message = fmt.Sprintf("What is in front of this server has to send %s to it. For HTTPS without anything in front, turn on acme.enabled in the settings.", host)
			if proxied {
				a.Message = fmt.Sprintf("The proxy in front of this server has to send %s to it too.", host)
			}
		}
		return open(own.Scheme, own.Port())
	case p.HTTPSPort == "" || domain.OnlyHere(host):
		if p.HTTPPort == "" {
			return open(own.Scheme, own.Port())
		}
		return open("http", p.HTTPPort)
	case covered:
		return open("https", p.HTTPSPort)
	case p.Certs == nil:
		if p.HTTPPort != "" {
			a.Message = "It answers without HTTPS: turn on acme.enabled in the settings, or put a certificate for this name in tls.cert_file."
			return open("http", p.HTTPPort)
		}
		a.State, a.Message = Failed, "There is no certificate for this name: turn on acme.enabled in the settings, or put one in tls.cert_file."
		return a
	}
	st, _ := p.Certs.Status(host)
	switch st.State {
	case "issued":
		return open("https", p.HTTPSPort)
	case "error":
		a.State = Failed
		a.Message = fmt.Sprintf("The certificate was refused: %s. The name has to lead to this server (a DNS record of type A with its address), with ports 80 and 443 open. It is asked for again by itself.", strings.TrimSuffix(st.Error, "."))
	default:
		a.State, a.Message = Waiting, "The certificate is being asked for. The name has to lead to this server (a DNS record of type A with its address), with ports 80 and 443 open."
	}
	return a
}

// Hosts are the addresses the apps have, in order.
func (s *Sites) Hosts() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.apps))
	for h := range s.apps {
		out = append(out, h)
	}
	slices.Sort(out)
	return out
}
