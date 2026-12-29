package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/llm"
	"github.com/capikit/capiflow/internal/nodes"
)

// What a workflow is tied to: the tables its steps use, the apps whose blocks
// call it, and what the assistant created in its conversation. Each item says
// whether it still exists, so a name a step points at but nobody created shows
// up as missing.

// linked is a table or an app tied to a workflow.
type linked struct {
	Kind   string `json:"kind"` // table or app
	Name   string `json:"name"`
	ID     string `json:"id,omitempty"` // apps
	Exists bool   `json:"exists"`
	Rows   *int64 `json:"rows,omitempty"` // tables
	// Via says how it is tied: "steps" (a step uses it), "app" (an app's
	// block calls the workflow), "assistant" (created in its conversation).
	Via   []string `json:"via"`
	Steps []string `json:"steps,omitempty"` // names of the steps that use it
}

type linkSet struct {
	order []*linked
	by    map[string]*linked
}

func (l *linkSet) add(kind, name, via, step string) *linked {
	name = strings.TrimSpace(name)
	if name == "" || strings.Contains(name, "{{") {
		return nil // empty, or chosen by an expression at run time
	}
	if l.by == nil {
		l.by = map[string]*linked{}
	}
	key := kind + "\x00" + strings.ToLower(name)
	it, ok := l.by[key]
	if !ok {
		it = &linked{Kind: kind, Name: name}
		l.by[key] = it
		l.order = append(l.order, it)
	}
	if !contains(it.Via, via) {
		it.Via = append(it.Via, via)
	}
	if step != "" && !contains(it.Steps, step) {
		it.Steps = append(it.Steps, step)
	}
	return it
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// stepLinks adds the tables the workflow's steps name in their settings.
func stepLinks(l *linkSet, wf domain.Workflow, reg *nodes.Registry) {
	for _, n := range wf.Graph.Nodes {
		node, ok := reg.Get(n.Type)
		if !ok {
			continue
		}
		for _, p := range node.Descriptor().Params {
			if p.Type == nodes.TTable {
				name, _ := n.Params[p.Name].(string)
				l.add("table", name, "steps", n.Name)
			}
		}
	}
}

// appLinks adds the apps with a block (form, button) that calls the workflow,
// by id or by name.
func appLinks(l *linkSet, wf domain.Workflow, apps []domain.App) {
	for _, a := range apps {
		for _, p := range a.Pages {
			for _, b := range p.AllBlocks() {
				if ref := propStr(b.Props, "workflow"); ref != "" && (ref == wf.ID || strings.EqualFold(ref, wf.Name)) {
					if it := l.add("app", a.Name, "app", ""); it != nil {
						it.ID = a.ID
					}
				}
			}
		}
	}
}

// assistantLinks adds what the assistant created in the conversation: tables
// (create_table) and apps (save_app), from the calls that did not fail.
func assistantLinks(l *linkSet, msgs []domain.Message) {
	var calls []llm.Part
	failed := map[string]bool{}
	for _, m := range msgs {
		var parts []llm.Part
		if json.Unmarshal(m.Parts, &parts) != nil {
			continue
		}
		for _, p := range parts {
			switch p.Type {
			case "tool_call":
				calls = append(calls, p)
			case "tool_result":
				if p.IsError {
					failed[p.ID] = true
				}
			}
		}
	}
	for _, c := range calls {
		if failed[c.ID] {
			continue
		}
		var in map[string]any
		if json.Unmarshal(c.Input, &in) != nil {
			continue
		}
		switch c.Name {
		case "create_table":
			name, _ := in["name"].(string)
			l.add("table", name, "assistant", "")
		case "save_app":
			app, _ := in["app"].(map[string]any)
			name, _ := app["name"].(string)
			l.add("app", name, "assistant", "")
		}
	}
}

// workflowResources answers GET /workspaces/{ws}/workflows/{id}/resources.
func (s *Server) workflowResources(w http.ResponseWriter, r *http.Request) {
	wf, ok := s.loadWorkflow(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.collectResources(r.Context(), wf))
}

func (s *Server) collectResources(ctx context.Context, wf domain.Workflow) map[string]any {
	var l linkSet
	stepLinks(&l, wf, s.Engine.Registry())
	apps, _ := s.Store.ListApps(ctx, wf.WorkspaceID)
	appLinks(&l, wf, apps)
	if conv, err := s.Store.ConversationForWorkflow(ctx, wf, wf.CreatedBy); err == nil {
		if msgs, err := s.Store.Messages(ctx, conv.ID); err == nil {
			assistantLinks(&l, msgs)
		}
	}

	// Whether each one exists now.
	for _, a := range apps {
		for _, it := range l.order {
			if it.Kind == "app" && (it.ID == a.ID || strings.EqualFold(it.Name, a.Name) || strings.EqualFold(it.Name, a.Slug)) {
				it.ID, it.Name, it.Exists = a.ID, a.Name, true
			}
		}
	}
	if s.UserData != nil {
		if tables, err := s.UserData.ListTables(ctx, wf.WorkspaceID); err == nil {
			for _, t := range tables {
				if it := l.by["table\x00"+strings.ToLower(t.Name)]; it != nil {
					rows := t.Rows
					it.Name, it.Exists, it.Rows = t.Name, true, &rows
				}
			}
		}
	}
	tables, called := []*linked{}, []*linked{}
	for _, it := range l.order {
		if it.Kind == "table" {
			tables = append(tables, it)
		} else {
			called = append(called, it)
		}
	}
	for _, list := range [][]*linked{tables, called} {
		slices.SortStableFunc(list, func(a, b *linked) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	}
	return map[string]any{"tables": tables, "apps": called}
}
