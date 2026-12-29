package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif" // the formats of the media library Go reads
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/media"
	"github.com/capikit/capiflow/internal/sites"
)

// Where an app is: at /apps/<id> of capiflow, and at the address of its own
// when it has one (internal/sites). People are given the second; a phone keeps
// on its home screen the one it was opened at.

// appAt is an app as its editors read it, with the address people open it at.
type appAt struct {
	domain.App
	// URL is the app at its own address, left out while nobody can open it
	// there.
	URL string `json:"url,omitempty"`
}

// reachedBy is the address a request came to, and whether a proxy in front
// did its HTTPS.
func (s *Server) reachedBy(r *http.Request) (own *url.URL, proxied bool) {
	own = &url.URL{Scheme: "http", Host: r.Host}
	if s.secureRequest(r) {
		own.Scheme = "https"
	}
	return own, own.Scheme == "https" && r.TLS == nil
}

// appURL is the app at its own address, with no slash at the end; "" without
// one.
func (s *Server) appURL(r *http.Request, a domain.App) string {
	if a.Domain == "" || s.Sites == nil {
		return ""
	}
	own, proxied := s.reachedBy(r)
	return s.Sites.URL(r.Context(), a.Domain, own, proxied)
}

// appsAt is a list of apps with the address people open each at. What is in
// front of the server may have to be asked about each, a few at a time and
// not for long: a list never waits for a capibox that does not answer.
func (s *Server) appsAt(r *http.Request, list []domain.App) []appAt {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	out := make([]appAt, len(list))
	few := make(chan struct{}, 8)
	var all sync.WaitGroup
	for i, a := range list {
		if out[i].App = a; a.Domain == "" {
			continue
		}
		few <- struct{}{}
		all.Go(func() {
			defer func() { <-few }()
			out[i].URL = s.appURL(r, a)
		})
	}
	all.Wait()
	return out
}

// getAppAddress says how the address of its own that an app has is doing.
func (s *Server) getAppAddress(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.App(r.Context(), wsID(r), chi.URLParam(r, "app"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeAddress(w, r, a)
}

func (s *Server) writeAddress(w http.ResponseWriter, r *http.Request, a domain.App) {
	own, proxied := s.reachedBy(r)
	writeJSON(w, http.StatusOK, s.Sites.Of(r.Context(), a.Domain, own, proxied))
}

// saveAppAddress gives an app an address of its own {domain}; an empty one
// takes it away.
func (s *Server) saveAppAddress(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.App(r.Context(), wsID(r), chi.URLParam(r, "app"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		Domain *string `json:"domain"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Domain == nil {
		s.fail(w, r, domain.Invalid("domain", "write the address, like shop.example.com, or \"\" to take it away"))
		return
	}
	if err := s.giveAddress(r, &a, *in.Domain); err != nil {
		s.fail(w, r, err)
		return
	}
	s.writeAddress(w, r, a)
}

// giveAddress changes the address of an app and notes it in the activity.
func (s *Server) giveAddress(r *http.Request, a *domain.App, typed string) error {
	had := a.Domain
	host, err := s.Sites.Give(r.Context(), *a, typed)
	if err != nil {
		return err
	}
	if a.Domain = host; host != had {
		s.auditEvent(r, domain.AuditEvent{Action: "app.address", Target: a.ID, TargetName: a.Name, ProjectID: a.ProjectID,
			Details: map[string]any{"domain": host, "previous": had}})
	}
	return nil
}

// appBody is an app as a request brings it. Its address is apart: one that is
// left out is kept.
type appBody struct {
	domain.App
	Domain *string `json:"domain"`
}

// addressFits refuses an address the app cannot have before anything is saved.
func (s *Server) addressFits(r *http.Request, a domain.App, typed *string) error {
	if typed == nil {
		return nil
	}
	_, err := s.Sites.Check(r.Context(), a, *typed)
	return err
}

// address is giveAddress for the address that comes with the whole app,
// which is saved by then.
func (s *Server) address(r *http.Request, a *domain.App, typed *string) error {
	if typed == nil {
		return nil
	}
	err := s.giveAddress(r, a, *typed)
	var refused *domain.ValidationError
	if errors.As(err, &refused) {
		return domain.Invalid("domain", fmt.Sprintf("the app is saved, but not its address: %s", refused.Message))
	}
	return err
}

// appManifest is what a phone or a computer reads when somebody puts the page
// on the home screen: the icon opens this app, under its own name, and not
// the panel. It answers who may open the app and nobody else.
func (s *Server) appManifest(w http.ResponseWriter, r *http.Request) {
	a, _, ok := s.openApp(w, r)
	if !ok {
		return
	}
	start := "/apps/" + a.ID
	if sites.AtOwnAddress(r.Context()) {
		start = "/"
	}
	// While it opens, and around it: the colour of its page.
	colour := a.Theme.Background
	switch {
	case colour != "":
	case a.Theme.Mode == "light":
		colour = "#ffffff"
	default:
		colour = "#17181c"
	}
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "private, no-cache")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": start, "start_url": start, "scope": start, "display": "standalone",
		"name": a.Name, "short_name": a.Name, "description": a.Description,
		"background_color": colour, "theme_color": colour,
		"icons": s.appIcons(r, a.Icon),
	})
}

// appIcons lists the pictures a phone may draw the app with: its own or,
// without one a phone takes (square, 192 pixels or more, PNG or WebP),
// capiflow's.
func (s *Server) appIcons(r *http.Request, icon string) []map[string]string {
	var out []map[string]string
	if icon != "" {
		own := map[string]string{"src": icon, "sizes": "any"}
		fits := true
		if id, ok := strings.CutPrefix(icon, media.Path("")); ok && s.Media != nil {
			it, f, err := s.Media.Open(r.Context(), id)
			if err != nil {
				fits = false
			} else {
				defer f.Close()
				own["type"] = it.Type
				fits = it.Type == "image/png" || it.Type == "image/webp"
				if c, _, err := image.DecodeConfig(f); err == nil {
					own["sizes"] = fmt.Sprintf("%dx%d", c.Width, c.Height)
					fits = fits && c.Width == c.Height && c.Width >= 192
				}
			}
		}
		if out = append(out, own); fits {
			return out
		}
	}
	return append(out,
		map[string]string{"src": "/icon-192.png", "sizes": "192x192", "type": "image/png"},
		map[string]string{"src": "/icon-512.png", "sizes": "512x512", "type": "image/png"},
		map[string]string{"src": "/icon-512.png", "sizes": "512x512", "type": "image/png", "purpose": "maskable"})
}
