package api

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/capikit/capiflow/internal/domain"
)

// Projects and what is in them: the list of apps takes ?project=ID|NAME (or
// ?project=none for those in no project), and an app has a move.

// projectFilter reads ?project=: all is true when the list is not filtered,
// otherwise id is the project kept ("" = none).
func (s *Server) projectFilter(r *http.Request) (id string, all bool, err error) {
	want := strings.TrimSpace(r.URL.Query().Get("project"))
	switch want {
	case "":
		return "", true, nil
	case "none":
		return "", false, nil
	}
	p, err := s.projectRef(r.Context(), wsID(r), want)
	return p.ID, false, err
}

// inProject keeps the items of one project.
func inProject[T any](list []T, project string, all bool, of func(T) string) []T {
	out := make([]T, 0, len(list))
	for _, x := range list {
		if all || of(x) == project {
			out = append(out, x)
		}
	}
	return out
}

// moveApp moves an app into another project; "" is none.
func (s *Server) moveApp(w http.ResponseWriter, r *http.Request) {
	a, err := s.Store.App(r.Context(), wsID(r), chi.URLParam(r, "app"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var in struct {
		ProjectID *string `json:"projectId"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.ProjectID == nil {
		s.fail(w, r, domain.Invalid("projectId", `required: a project id, or "" for no project`))
		return
	}
	to := strings.TrimSpace(*in.ProjectID)
	if err := s.checkProjectID(r, to); err != nil {
		s.fail(w, r, err)
		return
	}
	if to != a.ProjectID {
		if err := s.Store.SetAppProject(r.Context(), a.WorkspaceID, a.ID, to); err != nil {
			s.fail(w, r, err)
			return
		}
		s.auditEvent(r, domain.AuditEvent{Action: "app.move", Target: a.ID, TargetName: a.Name, ProjectID: to,
			Details: map[string]any{"from": a.ProjectID, "to": to}})
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": a.Slug, "from": a.ProjectID, "to": to})
}

// checkProjectID refuses a project id that is not one of the workspace's.
func (s *Server) checkProjectID(r *http.Request, id string) error {
	if id == "" {
		return nil
	}
	if _, err := s.Store.Project(r.Context(), wsID(r), id); err != nil {
		return domain.Invalid("projectId", "unknown project")
	}
	return nil
}
