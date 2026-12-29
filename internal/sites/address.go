package sites

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

// Give makes an app answer at an address of its own, instead of the one it
// had; an empty one takes it away. What is in front of the server hears of it
// first: an address that it refuses is not kept.
func (s *Sites) Give(ctx context.Context, a domain.App, typed string) (string, error) {
	host, err := s.Check(ctx, a, typed)
	if err != nil || host == a.Domain {
		return host, err
	}
	if host != "" {
		if err := s.lead(ctx, host); err != nil {
			return "", err
		}
	}
	if err := s.Store.SetAppDomain(ctx, a.WorkspaceID, a.ID, host); err != nil {
		s.release(ctx, host)
		return "", err
	}
	s.release(ctx, a.Domain)
	return host, s.Reload(ctx)
}

// Check reads an address typed for an app and refuses one it cannot have,
// without changing anything.
func (s *Sites) Check(ctx context.Context, a domain.App, typed string) (string, error) {
	host, err := domain.AppHost(typed)
	if err != nil || host == "" || host == a.Domain {
		return host, err
	}
	if s.IsPanel(host) {
		return "", domain.Invalid("domain", fmt.Sprintf("%s is where people open capiflow itself: an app needs a name of its own", host))
	}
	switch other, err := s.Store.AppAt(ctx, host); {
	case err == nil && other.ID != a.ID:
		return "", domain.ErrDomainTaken(host)
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return "", err
	}
	return host, nil
}

// Gone lets go of the addresses of apps that were deleted.
func (s *Sites) Gone(ctx context.Context, hosts ...string) error {
	for _, h := range hosts {
		s.release(ctx, h)
	}
	return s.Reload(ctx)
}

// LetGo takes the names away from what is in front of the server, before that
// changes; Again tells them to the new one. A name it refuses says so in its
// state (Of).
func (s *Sites) LetGo(ctx context.Context) {
	for _, h := range s.Hosts() {
		s.release(ctx, h)
	}
}

// Again tells the names to what is in front of the server.
func (s *Sites) Again(ctx context.Context) {
	for _, h := range s.Hosts() {
		if err := s.lead(ctx, h); err != nil {
			s.Log.Warn("an address of an app does not lead here", "address", h, "error", err)
		}
	}
}

func (s *Sites) fronted(ctx context.Context) bool { return s.Front != nil && s.Front.On(ctx) }

func (s *Sites) lead(ctx context.Context, host string) error {
	if !s.fronted(ctx) {
		return nil
	}
	if err := s.Front.Lead(ctx, host); err != nil {
		var refused *domain.ValidationError
		if errors.As(err, &refused) {
			return err
		}
		return domain.Invalid("domain", fmt.Sprintf("the capibox did not take %s: %v", host, err))
	}
	return nil
}

// release never fails the change that lets go of a name: a domain that stays
// in the capibox leads to a page that says there is nothing.
func (s *Sites) release(ctx context.Context, host string) {
	if host == "" || !s.fronted(ctx) {
		return
	}
	if err := s.Front.Release(ctx, host); err != nil {
		s.Log.Warn("the capibox still has the domain of an app that let go of it", "domain", host, "error", err)
	}
}

// Of says how the address of an app is (see At).
func (s *Sites) Of(ctx context.Context, host string, own *url.URL, proxied bool) Address {
	if host == "" || !s.fronted(ctx) {
		return s.At(host, own, proxied)
	}
	ctx, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	a := s.Front.Look(ctx, host)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.looked == nil {
		s.looked = map[string]looked{}
	}
	s.looked[host] = looked{a, time.Now()}
	return a
}

// URL is where people open the app of an address; "" while nobody can. What
// is in front of the server is asked now and then, not for every link.
func (s *Sites) URL(ctx context.Context, host string, own *url.URL, proxied bool) string {
	s.mu.RLock()
	last, ok := s.looked[host]
	s.mu.RUnlock()
	if ok && s.fronted(ctx) && time.Since(last.at) < lookAgain {
		return last.Address.URL
	}
	return s.Of(ctx, host, own, proxied).URL
}

// looked is what was seen of an address in front of the server.
type looked struct {
	Address
	at time.Time
}

const (
	lookTime  = 5 * time.Second
	lookAgain = 30 * time.Second
)
