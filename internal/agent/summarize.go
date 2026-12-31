package agent

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/capikit/assistant"
	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/domain"
)

// stored are the messages of a conversation as the library reads them: those
// that a summary replaced are still there, and assistant.History leaves them
// out of what the model is sent.
func stored(msgs []domain.Message) []assistant.Stored {
	out := make([]assistant.Stored, len(msgs))
	for i, m := range msgs {
		out[i] = assistant.Stored{ID: m.ID, Role: m.Role}
		_ = json.Unmarshal(m.Parts, &out[i].Parts)
	}
	return out
}

// summary is how this conversation is summarised.
func (r *run) summary(p llm.Provider, info llm.Info, model string, window int) assistant.Summary {
	return assistant.Summary{Provider: p, Kind: info.Kind, Model: model, Window: window, Reasoning: offFor(r.opts.Effort),
		System: `You summarise a conversation between a user and an assistant that builds automations (workflows) in capiflow, so the assistant can continue the work without the original messages. Write only the summary.`,
		Built:  "what is already built (step names and key settings)",
		State:  "the workflow's steps and key settings as last changed, tables, connections, ids and values that matter"}
}

// said words the errors of a summary for people.
func said(err error) error {
	if errors.Is(err, assistant.ErrNothingToSummarise) {
		return domain.Invalid("conversation", "there is nothing to summarise yet")
	}
	return err
}

// compactNow summarises on request, whatever the conversation's size.
func (r *run) compactNow(focus string) error {
	p, info, model, err := r.provider(r.opts.ProviderID, r.opts.Model)
	if err != nil {
		return err
	}
	if _, ok := p.(llm.ExternalAgent); ok {
		return domain.Invalid("providerId", info.Name+" keeps its own conversation; pick another model to summarise")
	}
	msgs, err := r.a.store.Messages(r.ctx, r.conv.ID)
	if err != nil {
		return err
	}
	s := r.summary(p, info, model, assistant.Window(r.ctx, p, info.Kind, model))
	s.Focus = focus
	return said(s.Now(&local{r: r}, stored(msgs)))
}

// effort is the reasoning effort of this run.
func (r *run) effort() string {
	switch r.opts.Effort {
	case "":
		return "high"
	case "off":
		return "low" // the newest Claude models always think a little
	}
	return r.opts.Effort
}

func validEffort(e string) bool {
	switch e {
	case "", "off", "low", "medium", "high", "max":
		return true
	}
	return false
}

// offFor keeps a summary call from thinking when the user turned thinking off.
func offFor(e string) string {
	if e == "off" {
		return "off"
	}
	return ""
}

// ContextInfo is how full the model's context window is.
type ContextInfo struct {
	Model     string `json:"model"`
	Used      int    `json:"used"`      // estimated tokens of the next call (prompt, tools, history)
	Window    int    `json:"window"`    // the model's context window
	CompactAt int    `json:"compactAt"` // tokens at which older turns get summarised
	Small     bool   `json:"small"`     // compact mode for small models
	External  bool   `json:"external,omitempty"`
}

// ContextUsage estimates what the next call to the model in opts would
// send, with the same measure that starts automatic summaries.
func (a *Agent) ContextUsage(ctx context.Context, user domain.User, wf domain.Workflow, conv domain.Conversation, opts Options) (ContextInfo, error) {
	r := &run{a: a, ctx: ctx, user: user, wsID: wf.WorkspaceID, wfID: wf.ID, conv: conv, opts: opts, inspected: map[string]bool{}}
	p, info, model, err := r.provider(opts.ProviderID, opts.Model)
	if errors.Is(err, llm.ErrProviderNotFound) {
		// A provider remembered by the browser that was removed since.
		return ContextInfo{}, domain.Invalid("providerId", "the chosen AI provider no longer exists: pick another one in the model menu")
	}
	if err != nil {
		return ContextInfo{}, err
	}
	if _, ok := p.(llm.ExternalAgent); ok {
		return ContextInfo{Model: model, External: true}, nil
	}
	tools, system := r.tools(), r.system()
	window := assistant.Window(ctx, p, info.Kind, model)
	small := r.compactFor(p, model) > 0
	if small {
		short := compactRun(tools)
		system, tools = short.System, short.Tools
	}
	msgs, err := a.store.Messages(ctx, conv.ID)
	if err != nil {
		return ContextInfo{}, err
	}
	used := assistant.Tokens(len(system) + assistant.ToolsSize(tools) + assistant.Size(assistant.History(stored(msgs))))
	return ContextInfo{Model: model, Used: used, Window: window,
		CompactAt: assistant.CompactAt(window), Small: small}, nil
}
