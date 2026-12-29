package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/capikit/capiflow/internal/agent"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/serverbox"
)

// capiflow runs no containers: a capibox does. The whole server may be linked
// to one (serverbox), which administrators see and change here, and each
// workspace has connections to the ones its steps ask for work.

// serverCapibox is the link of the server, and where the code of other
// languages runs now: "capibox", "docker" or "" (nowhere).
type serverCapibox struct {
	serverbox.Status
	Code string `json:"code"`
}

// boxAdmin lets administrators of the server through.
func (s *Server) boxAdmin(w http.ResponseWriter, r *http.Request) bool {
	if !userFrom(r).IsAdmin {
		writeError(w, http.StatusForbidden, "forbidden", "only administrators of the server see and change the capibox it is linked to")
		return false
	}
	return true
}

func (s *Server) getServerCapibox(w http.ResponseWriter, r *http.Request) {
	if s.boxAdmin(w, r) {
		s.writeServerCapibox(w, r)
	}
}

func (s *Server) writeServerCapibox(w http.ResponseWriter, r *http.Request) {
	out := serverCapibox{Status: s.Box.Status(r.Context())}
	switch {
	case out.From != "":
		out.Code = "capibox"
	case s.Docker != nil && s.Docker(r.Context()):
		out.Code = "docker"
	}
	writeJSON(w, http.StatusOK, out)
}

// saveServerCapibox links the server to a capibox that answers, or changes
// the link: what the request leaves out stays.
func (s *Server) saveServerCapibox(w http.ResponseWriter, r *http.Request) {
	if !s.boxAdmin(w, r) {
		return
	}
	var in serverbox.Change
	if !decode(w, r, &in) {
		return
	}
	if err := s.Box.Save(r.Context(), in); err != nil {
		s.failBox(w, r, err)
		return
	}
	link, _ := s.Box.Link()
	s.auditServer(r, domain.AuditEvent{Action: "instance.capibox.save", Target: link.URL, TargetName: link.URL,
		Details: map[string]any{"workspace": link.Workspace, "newKey": in.Key != nil}})
	s.writeServerCapibox(w, r)
}

func (s *Server) removeServerCapibox(w http.ResponseWriter, r *http.Request) {
	if !s.boxAdmin(w, r) {
		return
	}
	link, was := s.Box.Link()
	if err := s.Box.Clear(r.Context()); err != nil {
		s.failBox(w, r, err)
		return
	}
	if was {
		s.auditServer(r, domain.AuditEvent{Action: "instance.capibox.remove", Target: link.URL, TargetName: link.URL})
	}
	w.WriteHeader(http.StatusNoContent)
}

// testServerCapibox tries a link without keeping it; with nothing in the
// request, the one there is.
func (s *Server) testServerCapibox(w http.ResponseWriter, r *http.Request) {
	if !s.boxAdmin(w, r) {
		return
	}
	var in serverbox.Change
	if !decodeOptional(w, r, &in) {
		return
	}
	about, err := s.Box.Test(r.Context(), in)
	if err != nil {
		s.failBox(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": about.Version, "workspace": about.Workspace})
}

func (s *Server) failBox(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, serverbox.ErrFixed) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	s.fail(w, r, err)
}

// listCapibox names what a capibox of the workspace has of a kind: only of
// the kinds that a step names, never its secrets. The connection is given by
// its id or its name; the only one needs none.
func (s *Server) listCapibox(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if !slices.Contains(agent.CapiboxKinds, kind) {
		s.fail(w, r, domain.Invalid("kind", "choose "+strings.Join(agent.CapiboxKinds, ", ")))
		return
	}
	box, err := s.Engine.Capibox(r.Context(), wsID(r), r.URL.Query().Get("connection"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list, err := box.List(r.Context(), kind)
	if err != nil {
		writeError(w, http.StatusBadGateway, "capibox", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, agent.CapiboxRows(list))
}
