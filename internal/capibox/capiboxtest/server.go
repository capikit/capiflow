// Package capiboxtest stands in for a capibox in tests.
package capiboxtest

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/capikit/capiflow/internal/capibox"
)

// Key opens every Server.
const Key = "cbx_made-up"

// Asked is a request that arrived.
type Asked struct {
	What string // METHOD /path, from the workspace on: POST /infra/apply
	Body string
}

// Server answers what a test tells it to and keeps what it was asked. Its
// key reaches one workspace, Shop.
type Server struct {
	*httptest.Server
	mu      sync.Mutex
	answers map[string]any
	asked   []Asked
}

// New starts one; it stops when the test ends.
func New(t testing.TB) *Server {
	s := &Server{answers: map[string]any{
		"GET /health":     map[string]any{"status": "ok", "version": "0.1.0"},
		"GET /workspaces": []map[string]any{{"id": "system", "name": "System"}, {"id": "ws-1", "name": "Shop"}},
	}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// Refusal is an answer that refuses.
type Refusal struct {
	Status        int
	Code, Message string
	Resource      string
	Done          []map[string]any // results, for an apply that stopped half way
}

// Answer sets what a request gets: a value, sent as JSON, a Refusal, a text
// sent as it is (lines of JSON), or a function that answers by itself.
func (s *Server) Answer(what string, with any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers[what] = with
}

// Asked is what arrived so far, but for what only finds the workspace.
func (s *Server) Asked() []Asked {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Asked(nil), s.asked...)
}

// Names are the requests of Asked without their bodies.
func (s *Server) Names() []string {
	var out []string
	for _, a := range s.Asked() {
		out = append(out, a.What)
	}
	return out
}

// Link is how a client reaches it.
func (s *Server) Link() capibox.Link { return capibox.Link{URL: s.URL, Key: Key} }

// Client is one that reaches it.
func (s *Server) Client(t testing.TB) *capibox.Client {
	c, err := capibox.New(s.Link(), s.Server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(strings.TrimPrefix(r.URL.RequestURI(), "/api/v1"), "/workspaces/ws-1")
	what := r.Method + " " + path
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	if path != "/workspaces" && path != "/health" {
		s.asked = append(s.asked, Asked{What: what, Body: string(body)})
	}
	with, known := s.answers[what]
	s.mu.Unlock()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+Key:
		refuse(w, Refusal{Status: http.StatusUnauthorized, Code: "unauthorized", Message: "sign in to continue"})
	case !known:
		refuse(w, Refusal{Status: http.StatusNotFound, Code: "not_found", Message: "not found: " + what})
	default:
		switch a := with.(type) {
		case func(http.ResponseWriter, *http.Request):
			r.Body = io.NopCloser(strings.NewReader(string(body)))
			a(w, r)
		case Refusal:
			refuse(w, a)
		case string:
			_, _ = io.WriteString(w, a)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(a)
		}
	}
}

func refuse(w http.ResponseWriter, a Refusal) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.Status)
	out := map[string]any{"error": map[string]any{"code": a.Code, "message": a.Message, "resource": a.Resource}}
	if a.Done != nil {
		out["results"] = a.Done
	}
	_ = json.NewEncoder(w).Encode(out)
}
