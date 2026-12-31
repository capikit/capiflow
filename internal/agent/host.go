package agent

import (
	"context"
	"strings"

	"github.com/capikit/assistant"
	"github.com/capikit/assistant/llm"
)

// local is the host of a turn that runs in the server's own process: what its
// loop (assistant.Run) needs from capiflow.
type local struct {
	r        *run
	provider llm.Provider
	info     llm.Info
	model    string
	window   int  // the model's context window
	small    bool // it runs compact
}

func (l *local) Ctx() context.Context { return l.r.ctx }

func (l *local) Plan() (assistant.Plan, error) {
	r := l.r
	p := assistant.Plan{Provider: l.provider, Kind: l.info.Kind, Model: l.model, System: r.system(), Tools: r.tools(),
		Live: liveTools, Parallel: []string{"delegate_task"},
		MaxSteps: r.a.maxIts, MaxOut: 64000, Effort: r.effort(), Reasoning: r.opts.Effort, Sub: r.sub != nil}
	for _, t := range p.Tools {
		if readTool(t.Name) {
			p.ReadOnly = append(p.ReadOnly, t.Name)
		}
	}
	if r.sub != nil {
		p.System, p.MaxSteps = r.sub.role.system(), 25
	} else {
		p.Short = compactRun(p.Tools)
	}
	if n := r.compactFor(l.provider, l.model); n > 0 {
		p.Fit(n)
		l.small = true
	}
	l.window = r.contextWindow(l.provider, l.info.Kind, l.model)
	return p, nil
}

func (l *local) History() ([]llm.Message, error) { return l.r.history() }

func (l *local) Compact(fixed int, force bool) error {
	r := l.r
	if !force {
		return r.autoCompact(l.provider, l.info, l.model, l.window, fixed)
	}
	msgs, err := r.a.store.Messages(r.ctx, r.conv.ID)
	if err != nil {
		return err
	}
	return r.compact(l.provider, l.info, l.model, l.window, buildHistory(msgs), true, true, "")
}

func (l *local) Save(role string, parts []llm.Part, kind, model string, u llm.Usage) error {
	return l.r.save(role, parts, kind, model, u)
}

func (l *local) Emit(event string, payload map[string]any) { l.r.emit(event, payload) }

func (l *local) Call(c llm.Part) llm.Part {
	r := l.r
	r.emit("agent.tool", map[string]any{"id": c.ID, "name": c.Name, "status": "running"})
	out, isErr := r.call(c)
	status := "done"
	if isErr {
		status = "error"
	}
	r.emit("agent.tool", map[string]any{"id": c.ID, "name": c.Name, "status": status})
	return llm.Part{Type: "tool_result", ID: c.ID, Name: c.Name, Content: out, IsError: isErr, Meta: r.takeSubMeta(c.ID)}
}

func (l *local) Left() (assistant.Owed, error) {
	if next := l.r.siteLeft(); next != "" {
		return assistant.Owed{Ask: next}, nil
	}
	return l.r.lookOver(l.small), nil
}

func (l *local) Warn(msg string, args ...any) {
	l.r.a.log.Warn(msg, append([]any{"conversation", l.r.conv.ID}, args...)...)
}

// liveTools read what changes without the assistant doing anything.
var liveTools = []string{"list_capibox", "list_executions", "get_execution", "query_table", "fetch_url"}

// readTool reports whether a tool changes nothing.
func readTool(name string) bool {
	for _, p := range []string{"get_", "list_", "search_", "query_", "fetch_", "app_guide", "product_docs"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
