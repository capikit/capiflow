package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/providers"
)

// The exported RealIP believes X-Forwarded-For only from a trusted proxy.
func TestRealIPExported(t *testing.T) {
	s := &Server{trusted: parseProxies([]string{"203.0.113.0/24"}, nil)}
	seen := ""
	h := s.RealIP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = clientIP(r) }))
	for _, c := range []struct{ peer, want string }{
		{"203.0.113.7:4000", "198.51.100.4"},
		{"192.0.2.1:4000", "192.0.2.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer
		r.Header.Set("X-Forwarded-For", "198.51.100.4")
		h.ServeHTTP(httptest.NewRecorder(), r)
		if seen != c.want {
			t.Errorf("peer %s: got %s, want %s", c.peer, seen, c.want)
		}
	}
}

// Every kind of error has its status and its body.
func TestErrorStatusAndBody(t *testing.T) {
	s := &Server{Deps: Deps{Log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	for _, c := range []struct {
		err  error
		code int
		body string
		msg  string
	}{
		{fmt.Errorf("chat: %w", providers.ErrNoProvider), 409, "no_provider", ""},
		{domain.ErrUnavailable, 503, "restarting", domain.ErrUnavailable.Error()},
		{fmt.Errorf("x: %w", domain.ErrForbidden), 403, "forbidden", "not allowed"},
		{fmt.Errorf("x: %w", domain.ErrUnauthorized), 401, "unauthorized", "sign in to continue"},
		{fmt.Errorf("x: %w", domain.ErrConflict), 409, "conflict", ""},
		{fmt.Errorf("x: %w", domain.Invalid("name", "write a name")), 400, "invalid", "name: write a name"},
		{errors.New("disk on fire"), 500, "internal", "something went wrong; check the server logs"},
	} {
		w := httptest.NewRecorder()
		s.fail(w, httptest.NewRequest("GET", "/", nil), c.err)
		var out struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%v: %v %s", c.err, err, w.Body)
		}
		if w.Code != c.code || out.Error.Code != c.body || c.msg != "" && out.Error.Message != c.msg {
			t.Errorf("%v: %d %+v, want %d %s %q", c.err, w.Code, out.Error, c.code, c.body, c.msg)
		}
	}
}
