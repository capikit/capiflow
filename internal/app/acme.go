package app

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"path/filepath"
	"syscall"
	"time"

	"github.com/caddyserver/certmagic"

	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/sites"
)

// acmeVaultScope is the vault scope of the certificate cache: its own data
// key, apart from every workspace's.
const acmeVaultScope = "system:acme"

// sealedStorage is where certmagic keeps the CA account key, the certificates
// with their private keys and the challenge tokens: its own file storage (with
// its folders and locks), each file sealed by the vault. A copy of the data
// directory (a backup, a stolen disk) then holds no usable private key without
// the master key, like every other secret capiflow keeps.
type sealedStorage struct {
	*certmagic.FileStorage
	vault *crypto.Vault
}

func (s sealedStorage) Store(ctx context.Context, key string, value []byte) error {
	sealed, err := s.vault.Encrypt(ctx, acmeVaultScope, value)
	if err != nil {
		return err
	}
	return s.FileStorage.Store(ctx, key, sealed)
}

func (s sealedStorage) Load(ctx context.Context, key string) ([]byte, error) {
	data, err := s.FileStorage.Load(ctx, key)
	if err != nil {
		return nil, err
	}
	plain, err := s.vault.Decrypt(ctx, acmeVaultScope, data)
	if err != nil {
		// An unreadable entry is requested again rather than stopping HTTPS.
		return nil, fs.ErrNotExist
	}
	return plain, nil
}

// Exists says no for an entry that does not open, or certmagic would take the
// certificate for kept and never request it.
func (s sealedStorage) Exists(ctx context.Context, key string) bool {
	info, err := s.Stat(ctx, key)
	if err != nil {
		return false
	}
	if info.IsTerminal {
		_, err = s.Load(ctx, key)
	}
	return err == nil
}

// openSites tells the addresses of the apps which public listeners there are,
// and returns what keeps their certificates (nil when automatic HTTPS is off).
func (a *App) openSites(certs *certReloader) *sites.Certs {
	pub := sites.Public{Host: a.Cfg.PublicHost}
	_, pub.HTTPPort, _ = net.SplitHostPort(a.Cfg.HTTPAddr)
	_, pub.HTTPSPort, _ = net.SplitHostPort(a.Cfg.HTTPSAddr)
	if certs != nil {
		pub.Cert = certs.get
	}
	// A paused server is a copy: its names lead to the real one, whose
	// certificates it must not ask for again.
	if a.Cfg.ACMEEnabled && !a.Cfg.Paused {
		pub.Certs = sites.NewCerts(sites.ACMEConfig{
			Email:     a.Cfg.ACMEEmail,
			Directory: a.Cfg.ACMEDirectory,
			Storage:   sealedStorage{&certmagic.FileStorage{Path: filepath.Join(a.Cfg.DataDir, "acme")}, a.Vault},
			HTTPAddr:  a.Cfg.HTTPAddr,
			HTTPSAddr: a.Cfg.HTTPSAddr,
			Log:       a.Log,
		})
	}
	a.Sites.SetPublic(pub)
	return pub.Certs
}

// publicServers starts the public listeners (http_addr and https_addr). They are bound here so a port capiflow may not use stops the
// start with a clear message instead of failing in the background.
func (a *App) publicServers(handler http.Handler) ([]*http.Server, error) {
	var out []*http.Server
	start := func(addr string, h http.Handler, tlsCfg *tls.Config) error {
		srv, err := a.listenPublic(addr, h, tlsCfg)
		if err == nil {
			out = append(out, srv)
		}
		return err
	}
	if a.Cfg.HTTPSAddr != "" {
		if err := start(a.Cfg.HTTPSAddr, a.Sites.PublicHTTPS(handler), a.Sites.PublicTLSConfig()); err != nil {
			return out, err
		}
	}
	if a.Cfg.HTTPAddr != "" {
		if err := start(a.Cfg.HTTPAddr, a.Sites.PublicHTTP(handler), nil); err != nil {
			for _, s := range out {
				_ = s.Close()
			}
			return nil, err
		}
	}
	return out, nil
}

// listenError explains a refused public port: below 1024 the service needs a
// permission (CAP_NET_BIND_SERVICE) that it gets only from the installer's
// --public-ports, so the message names that command.
func listenError(addr string, err error) error {
	if errors.Is(err, syscall.EACCES) {
		return fmt.Errorf("listen on %s: %w (ports below 1024 need a permission this service lacks; grant it with: sudo capiflow local install --public-ports)", addr, err)
	}
	return fmt.Errorf("listen on %s: %w", addr, err)
}

// listenPublic binds addr and serves h on it, over TLS with tlsCfg.
func (a *App) listenPublic(addr string, h http.Handler, tlsCfg *tls.Config) (*http.Server, error) {
	ln, err := listen(addr, a.Log)
	if err != nil {
		return nil, listenError(addr, err)
	}
	srv := &http.Server{Handler: h, TLSConfig: tlsCfg, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	scheme := "http://"
	if tlsCfg != nil {
		scheme = "https://"
	}
	a.Log.Info("the apps with an address of their own answer here", "url", scheme+ln.Addr().String())
	go func() {
		var err error
		if tlsCfg != nil {
			err = srv.ServeTLS(ln, "", "")
		} else {
			err = srv.Serve(ln)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.Log.Error("public listener stopped", "addr", ln.Addr().String(), "error", err)
		}
	}()
	return srv, nil
}
