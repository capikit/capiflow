package sites

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/certmagic"
)

// fakeCA is a tiny ACME server for tests: every order is already authorized
// (status ready), so no challenge is needed, and finalize signs the CSR with
// a throwaway CA. Nothing leaves the machine.
type fakeCA struct {
	srv      *httptest.Server
	requests atomic.Int32
	orders   atomic.Int32
	fail     atomic.Bool // answer new orders with an error
	old      atomic.Bool // sign as if 80 days ago: 10 are left, so it is time to renew
	// prove makes orders wait for a proof of this kind (http-01,
	// tls-alpn-01), which check looks for the way a CA does.
	prove  string
	check  func(host, token string) error
	host   string
	proved atomic.Bool
	caKey  *ecdsa.PrivateKey
	caCert *x509.Certificate
	mu     sync.Mutex
	issued []byte
}

func newFakeCA(t *testing.T, fail bool) *fakeCA {
	t.Helper()
	f := &fakeCA{}
	f.fail.Store(fail)
	f.caKey, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Fake Test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true,
		BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &f.caKey.PublicKey, f.caKey)
	if err != nil {
		t.Fatal(err)
	}
	f.caCert, _ = x509.ParseCertificate(der)
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeCA) serve(w http.ResponseWriter, r *http.Request) {
	f.requests.Add(1)
	base := f.srv.URL
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Replay-Nonce", base64.RawURLEncoding.EncodeToString([]byte(time.Now().String())))
	payload := func() []byte {
		var jws struct{ Payload string }
		_ = json.NewDecoder(r.Body).Decode(&jws)
		b, _ := base64.RawURLEncoding.DecodeString(jws.Payload)
		return b
	}
	switch r.URL.Path {
	case "/dir":
		_ = json.NewEncoder(w).Encode(map[string]string{"newNonce": base + "/nonce", "newAccount": base + "/acct", "newOrder": base + "/order"})
	case "/nonce":
		w.WriteHeader(http.StatusOK)
	case "/acct":
		w.Header().Set("Location", base+"/acct/1")
		w.WriteHeader(http.StatusCreated)
		io.WriteString(w, `{"status":"valid"}`)
	case "/order":
		f.orders.Add(1)
		if f.fail.Load() {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"type":"urn:ietf:params:acme:error:rejectedIdentifier","detail":"the test CA refuses this name"}`)
			return
		}
		w.Header().Set("Location", base+"/order/1")
		w.WriteHeader(http.StatusCreated)
		if f.prove != "" {
			var o struct{ Identifiers []struct{ Value string } }
			_ = json.Unmarshal(payload(), &o)
			f.host = o.Identifiers[0].Value
			io.WriteString(w, `{"status":"pending","authorizations":["`+base+`/authz"],"finalize":"`+base+`/finalize"}`)
			return
		}
		io.WriteString(w, `{"status":"ready","authorizations":[],"finalize":"`+base+`/finalize"}`)
	case "/order/1":
		io.WriteString(w, `{"status":"ready","authorizations":["`+base+`/authz"],"finalize":"`+base+`/finalize"}`)
	case "/authz", "/challenge":
		if r.URL.Path == "/challenge" {
			if err := f.check(f.host, "the-token"); err == nil {
				f.proved.Store(true)
			}
		}
		status := "pending"
		if f.proved.Load() {
			status = "valid"
		}
		ch := `{"type":"` + f.prove + `","url":"` + base + `/challenge","token":"the-token","status":"` + status + `"}`
		if r.URL.Path == "/challenge" {
			io.WriteString(w, ch)
			return
		}
		io.WriteString(w, `{"identifier":{"type":"dns","value":"`+f.host+`"},"status":"`+status+`","challenges":[`+ch+`]}`)
	case "/finalize":
		var req struct{ CSR string }
		_ = json.Unmarshal(payload(), &req)
		der, _ := base64.RawURLEncoding.DecodeString(req.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		from := time.Now().Add(-time.Minute)
		if f.old.Load() {
			from = from.Add(-80 * 24 * time.Hour)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: csr.DNSNames[0]},
			DNSNames: csr.DNSNames, NotBefore: from, NotAfter: from.Add(90 * 24 * time.Hour),
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, KeyUsage: x509.KeyUsageDigitalSignature}
		ld, err := x509.CreateCertificate(rand.Reader, leaf, f.caCert, csr.PublicKey, f.caKey)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		f.issued = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ld}),
			pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.caCert.Raw})...)
		f.mu.Unlock()
		w.Header().Set("Location", base+"/order/1")
		io.WriteString(w, `{"status":"valid","certificate":"`+base+`/cert"}`)
	case "/cert":
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		w.Write(f.issued)
	default:
		http.NotFound(w, r)
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func ecdsaHello(name string) *tls.ClientHelloInfo {
	return &tls.ClientHelloInfo{ServerName: name, CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}}
}

func certsAt(t *testing.T, ca *fakeCA, dir string, more ...func(*ACMEConfig)) *Certs {
	t.Helper()
	cfg := ACMEConfig{Directory: ca.srv.URL + "/dir", Storage: &certmagic.FileStorage{Path: dir}, Log: quietLog()}
	for _, f := range more {
		f(&cfg)
	}
	c := NewCerts(cfg)
	t.Cleanup(c.cache.Stop)
	return c
}

func TestCertsIssueOnlyForAllowedHosts(t *testing.T) {
	ca := newFakeCA(t, false)
	dir, ctx := t.TempDir(), context.Background()
	c := certsAt(t, ca, dir)
	c.SetHosts([]string{"Shop.Example.com."})

	if _, err := c.GetCertificate(ecdsaHello("evil.example.com")); err == nil {
		t.Fatal("a host that is no app's must get no certificate")
	}
	if _, err := c.GetCertificate(ecdsaHello("shop.example.com")); err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("a visitor before the certificate: %v", err)
	}
	if n := ca.requests.Load(); n != 0 {
		t.Fatalf("handshakes contacted the CA %d times", n)
	}
	if st, _ := c.Status("shop.example.com"); st.State != "pending" {
		t.Fatalf("before issuing: %+v", st)
	}

	c.pass(ctx) // the background request, ahead of the first visitor
	st, ok := c.Status("shop.example.com")
	if !ok || st.State != "issued" || st.Issuer != "Fake Test CA" || st.NotAfter == nil || st.NotAfter.Before(time.Now().Add(80*24*time.Hour)) {
		t.Fatalf("after issuing: %+v", st)
	}
	cert, err := c.GetCertificate(ecdsaHello("shop.example.com"))
	if err != nil || cert.Leaf.VerifyHostname("shop.example.com") != nil {
		t.Fatalf("handshake: %v", err)
	}

	// A restart uses the certificate kept.
	again := certsAt(t, ca, dir)
	again.SetHosts([]string{"shop.example.com"})
	again.pass(ctx)
	if st, _ := again.Status("shop.example.com"); st.State != "issued" || ca.orders.Load() != 1 {
		t.Fatalf("after a restart: %+v, %d orders", st, ca.orders.Load())
	}

	// A host taken off the list loses its policy, even with a cached certificate.
	c.SetHosts(nil)
	if _, err := c.GetCertificate(ecdsaHello("shop.example.com")); err == nil {
		t.Fatal("a removed host must get no certificate")
	}
	if c.current("shop.example.com") != nil {
		t.Fatal("a removed host's certificate must not be renewed any more")
	}
	if err := c.event(ctx, "cert_obtaining", map[string]any{"identifier": "shop.example.com", "renewal": true}); err == nil {
		t.Fatal("a renewal under way for a removed host must stop")
	}
}

func TestCertsBackOffAfterFailure(t *testing.T) {
	ca := newFakeCA(t, true)
	c, ctx := certsAt(t, ca, t.TempDir()), context.Background()
	c.SetHosts([]string{"shop.example.com"})
	c.pass(ctx)
	st, _ := c.Status("shop.example.com")
	if st.State != "error" || !strings.Contains(st.Error, "refuses") || st.NextTry == nil || time.Until(*st.NextTry) < 4*time.Minute {
		t.Fatalf("status after a failure: %+v", st)
	}
	orders := ca.orders.Load()
	// Visitors during the back-off do not hit the CA again.
	for range 3 {
		if _, err := c.GetCertificate(ecdsaHello("shop.example.com")); err == nil {
			t.Fatal("expected the remembered error")
		}
	}
	c.pass(ctx)
	if ca.orders.Load() != orders {
		t.Fatalf("the CA was asked again during the back-off: %d orders", ca.orders.Load())
	}
	retry := func() CertStatus {
		c.mu.Lock()
		c.status["shop.example.com"].next = time.Time{}
		c.mu.Unlock()
		c.pass(ctx)
		st, _ := c.Status("shop.example.com")
		return st
	}
	if st := retry(); time.Until(*st.NextTry) < 9*time.Minute {
		t.Fatalf("second failure should wait about 10 minutes: %+v", st)
	}
	ca.fail.Store(false)
	if st := retry(); st.State != "issued" || st.Error != "" {
		t.Fatalf("once the CA accepts: %+v", st)
	}
}

// renewals counts the runs of TestCertsRenew. certmagic remembers in the whole
// process which names failed, so each run has a name of its own.
var renewals atomic.Int32

// Certificates are renewed on their own; a renewal that fails keeps the
// certificate in service until it expires. The test says when certmagic looks
// for what is due and what day it is: nothing here depends on how fast the
// computer is.
func TestCertsRenew(t *testing.T) {
	t.Parallel()
	ca := newFakeCA(t, false)
	shop := fmt.Sprintf("shop%d.example.com", renewals.Add(1))
	dir, ctx := t.TempDir(), context.Background()
	c := certsAt(t, ca, dir)
	c.SetHosts([]string{shop})
	ca.old.Store(true)
	c.pass(ctx)
	first := c.current(shop)
	if first == nil || ca.orders.Load() != 1 {
		t.Fatalf("the first one: %v, %d orders", first != nil, ca.orders.Load())
	}
	// look has certmagic see what is due, as it does by itself every few
	// minutes. It renews in the background.
	look := func() {
		t.Helper()
		if err := c.cache.RenewManagedCertificates(ctx); err != nil {
			t.Fatal(err)
		}
	}
	look()
	for c.current(shop).SerialNumber.Cmp(first.SerialNumber) == 0 {
		time.Sleep(time.Millisecond)
	}
	second := c.current(shop)
	if st, _ := c.Status(shop); st.State != "issued" || !st.NotAfter.Equal(second.NotAfter) {
		t.Fatalf("after the renewal: %+v", st)
	}
	if got, err := c.GetCertificate(ecdsaHello(shop)); err != nil || got.Leaf.SerialNumber.Cmp(second.SerialNumber) != 0 {
		t.Fatalf("the new one must be served: %v", err)
	}

	// It looks again until it tries: the renewal before may be still ending.
	ca.fail.Store(true)
	failed := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.status[shop].renewing != ""
	}
	for look(); !failed(); look() {
		time.Sleep(time.Millisecond)
	}
	if st, _ := c.Status(shop); st.State != "issued" || !st.NotAfter.Equal(second.NotAfter) {
		t.Fatalf("still valid: %+v", st)
	}
	if _, err := c.GetCertificate(ecdsaHello(shop)); err != nil {
		t.Fatalf("still valid, so still served: %v", err)
	}
	later := func() time.Time { return second.NotAfter.Add(time.Hour) }
	c.now = later
	if st, _ := c.Status(shop); st.State != "error" || !strings.Contains(st.Error, "expired") || !strings.Contains(st.Error, "refuses") {
		t.Fatalf("after it expired: %+v", st)
	}

	// A server that was off for long renews what expired meanwhile.
	ca.fail.Store(false)
	ca.old.Store(false)
	late := certsAt(t, ca, dir)
	late.now = later
	late.SetHosts([]string{shop})
	late.pass(ctx)
	if st, _ := late.Status(shop); st.State != "issued" || !st.NotAfter.After(later()) {
		t.Fatalf("expired while off: %+v", st)
	}
}

// acmeIdentifier marks the certificate that is a TLS-ALPN-01 proof (RFC 8737).
var acmeIdentifier = asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 31}

// The CA finds its proof on the public listeners, with each kind.
func TestCertsProveTheName(t *testing.T) {
	for _, kind := range []string{"http-01", "tls-alpn-01"} {
		t.Run(kind, func(t *testing.T) {
			ca := newFakeCA(t, false)
			ca.prove = kind
			plain, _ := net.Listen("tcp", "127.0.0.1:0")
			secure, _ := net.Listen("tcp", "127.0.0.1:0")
			defer plain.Close()
			defer secure.Close()
			c := certsAt(t, ca, t.TempDir(), func(cfg *ACMEConfig) {
				cfg.HTTPAddr, cfg.HTTPSAddr = plain.Addr().String(), secure.Addr().String()
			})
			r := &Sites{Store: apps{"shop.example.com": "shop"}, Log: quietLog()}
			r.SetPublic(Public{Certs: c, HTTPPort: "80", HTTPSPort: "443"})
			if err := r.Reload(context.Background()); err != nil {
				t.Fatal(err)
			}
			next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "page") })
			go http.Serve(plain, r.PublicHTTP(next))
			go (&http.Server{Handler: r.PublicHTTPS(next), TLSConfig: r.PublicTLSConfig(), ErrorLog: log.New(io.Discard, "", 0)}).ServeTLS(secure, "", "")
			ca.check = func(host, token string) error {
				if kind == "http-01" {
					req, _ := http.NewRequest("GET", "http://"+plain.Addr().String()+"/.well-known/acme-challenge/"+token, nil)
					req.Host = host
					res, err := http.DefaultTransport.RoundTrip(req)
					if err != nil {
						return err
					}
					defer res.Body.Close()
					if b, _ := io.ReadAll(res.Body); !strings.HasPrefix(string(b), token+".") {
						return fmt.Errorf("%d %q", res.StatusCode, b)
					}
					return nil
				}
				conn, err := tls.Dial("tcp", secure.Addr().String(), &tls.Config{ServerName: host, NextProtos: []string{"acme-tls/1"}, InsecureSkipVerify: true})
				if err != nil {
					return err
				}
				defer conn.Close()
				leaf := conn.ConnectionState().PeerCertificates[0]
				for _, e := range leaf.Extensions {
					if e.Id.Equal(acmeIdentifier) && e.Critical && leaf.VerifyHostname(host) == nil {
						return nil
					}
				}
				return errors.New("not the proof")
			}
			c.SetHosts([]string{"shop.example.com"})
			c.pass(context.Background())
			if st, _ := c.Status("shop.example.com"); st.State != "issued" || !ca.proved.Load() {
				t.Fatalf("%+v, proved %v", st, ca.proved.Load())
			}
			conn, err := tls.Dial("tcp", secure.Addr().String(), &tls.Config{ServerName: "shop.example.com", InsecureSkipVerify: true})
			if err != nil {
				t.Fatal(err)
			}
			conn.Close()
			if _, err := tls.Dial("tcp", secure.Addr().String(), &tls.Config{ServerName: "evil.example.org", NextProtos: []string{"acme-tls/1"}, InsecureSkipVerify: true}); err == nil {
				t.Fatal("a challenge nobody asked for must get nothing")
			}
		})
	}
}
