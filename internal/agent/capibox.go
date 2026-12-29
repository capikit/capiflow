package agent

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
)

// capiflow runs no containers: a capibox does, and a workflow asks it for work
// by the names of what it has. This is how the assistant learns those names.

// CapiboxKinds are the kinds of things of a capibox that a step names.
var CapiboxKinds = []string{"container", "job", "build", "volume", "registry", "domain", "addresses"}

// CapiboxHelp and CapiboxArgs tell a model what list_capibox does and takes:
// the assistant's, and that of an external agent over MCP.
const CapiboxHelp = "List what the workspace's capibox has of one kind, and how each one is: the names that the capibox.* steps and git.fetch take."

func CapiboxArgs() map[string]any {
	return map[string]any{"kind": map[string]any{"type": "string", "enum": CapiboxKinds}, "connection": str("the name of its connection, when there are several")}
}

// CapiboxRows is what is told of things of a capibox: the name of each, and
// how it is.
func CapiboxRows(list []capibox.Object) []map[string]any {
	rows := make([]map[string]any, 0, len(list))
	for _, o := range list {
		row := map[string]any{"name": o.Name}
		for k, v := range map[string]string{"state": o.Status.State, "summary": o.Status.Summary, "reason": o.Status.Reason, "message": o.Status.Message} {
			if v != "" {
				row[k] = v
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// severalOf is what several of a kind are called, when it is not with an s.
var severalOf = map[string]string{"registry": "registries", "addresses": "addresses"}

// listCapibox names what a capibox has of a kind, and how each one is.
func (r *run) listCapibox(in map[string]any) (any, error) {
	kind := strings.ToLower(s(in, "kind"))
	if !slices.Contains(CapiboxKinds, kind) {
		return nil, fmt.Errorf("say which kind: %s", strings.Join(CapiboxKinds, ", "))
	}
	box, err := r.a.eng.Capibox(r.ctx, r.wsID, s(in, "connection"))
	if errors.Is(err, engine.ErrNoCapibox) {
		return nil, fmt.Errorf("%w. The person does that: request_credential (type %s) opens the form for them", err, engine.CapiboxConnection)
	}
	if err != nil {
		return nil, err
	}
	list, err := box.List(r.ctx, kind)
	if err != nil {
		return nil, err
	}
	return map[string]any{cmp.Or(severalOf[kind], kind+"s"): CapiboxRows(list)}, nil
}

// inCapibox reports whether a step works in a capibox, and was not told which.
func inCapibox(n domain.Node) bool {
	if n.Type == "git.fetch" { // its connection is that of the git host
		name, _ := n.Params["capibox"].(string)
		return strings.TrimSpace(name) == ""
	}
	return strings.HasPrefix(n.Type, "capibox.") && n.Credential == ""
}
