package store

import (
	"context"
	"slices"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
)

// A connection is in use while a step has it, as the workflow is drawn or as
// it is published.
func TestConnectionUses(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	u, ws := seed(t, st)
	graph := func(uses ...string) (g domain.Graph) {
		for i := 0; i < len(uses); i += 2 {
			g.Nodes = append(g.Nodes, domain.Node{ID: uses[i], Name: uses[i], Type: "http.request", Credential: uses[i+1]})
		}
		return g
	}
	orders := &domain.Workflow{WorkspaceID: ws.ID, Name: "Orders", CreatedBy: u.ID, Graph: graph("Send", "shop", "Read", "shop", "Tell", "mail")}
	must(t, st.CreateWorkflow(ctx, orders))
	if _, err := st.PublishWorkflow(ctx, *orders, "", u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveWorkflowGraph(ctx, orders.ID, orders.Revision, graph("Send", "shop", "Ask", "shop")); err != nil {
		t.Fatal(err)
	}
	must(t, st.CreateWorkflow(ctx, &domain.Workflow{WorkspaceID: ws.ID, Name: "Billing", CreatedBy: u.ID, Graph: graph("Charge", "mail")}))
	must(t, st.CreateWorkflow(ctx, &domain.Workflow{WorkspaceID: "another", Name: "Not of this one", Graph: graph("Send", "shop")}))

	uses := func(id string) (out []string) {
		t.Helper()
		list, err := st.ConnectionUses(ctx, ws.ID, id)
		must(t, err)
		for _, w := range list {
			out = append(out, w.Workflow)
			out = append(out, w.Steps...)
		}
		return out
	}
	for id, want := range map[string][]string{
		"shop": {"Orders", "Send", "Ask", "Read"},
		"mail": {"Billing", "Charge", "Orders", "Tell"},
		"none": nil,
	} {
		if got := uses(id); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", id, got, want)
		}
	}
}
