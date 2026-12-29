package store

import (
	"context"
	"slices"

	"github.com/capikit/capiflow/internal/domain"
)

// WorkflowUse is a workflow with steps that use a connection.
type WorkflowUse struct {
	ID       string   `json:"workflowId"`
	Workflow string   `json:"workflow"`
	Steps    []string `json:"steps"`
}

// ConnectionUses lists the steps that use a connection, in the drafts and in
// the published versions of the workspace.
func (s *Store) ConnectionUses(ctx context.Context, workspaceID, credentialID string) ([]WorkflowUse, error) {
	var rows []workflowRow
	if err := s.rd.NewSelect().Model(&rows).Where("workspace_id = ?", workspaceID).Order("name ASC").Scan(ctx); err != nil {
		return nil, err
	}
	out := []WorkflowUse{}
	for _, r := range rows {
		graphs := []domain.Graph{r.Graph}
		if r.PublishedVersionID != nil {
			v, err := s.Version(ctx, *r.PublishedVersionID)
			if err != nil {
				return nil, err
			}
			graphs = append(graphs, v.Graph)
		}
		use := WorkflowUse{ID: r.ID, Workflow: r.Name}
		for _, g := range graphs {
			for _, n := range g.Nodes {
				if n.Credential == credentialID && !slices.Contains(use.Steps, n.Name) {
					use.Steps = append(use.Steps, n.Name)
				}
			}
		}
		if len(use.Steps) > 0 {
			out = append(out, use)
		}
	}
	return out, nil
}
