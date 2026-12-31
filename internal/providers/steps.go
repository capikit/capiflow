package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/nodes"
)

// Complete implements nodes.LLM for AI nodes inside workflows.
func (m *Manager) Complete(ctx context.Context, req nodes.CompleteRequest) (string, error) {
	p, _, err := m.Get(ctx, req.WorkspaceID, req.ProviderID)
	if err != nil {
		return "", err
	}
	max := req.MaxTokens
	if max <= 0 {
		max = 16000
	}
	// The steps check the answer themselves, so one without the schema works.
	resp, err := llm.Complete(ctx, p, llm.Request{Model: req.Model, System: req.System, MaxTokens: max, JSON: req.JSON, Effort: "low",
		Schema: req.Schema, Temperature: req.Temperature,
		Messages: []llm.Message{{Role: "user", Parts: []llm.Part{{Type: "text", Text: req.Prompt}}}}})
	if err != nil {
		return "", err
	}
	if resp.StopReason == "refusal" {
		return "", errors.New("the model declined this request")
	}
	return resp.Message.Text(), nil
}

// Chat implements nodes.ToolLLM: one model turn of a conversation with tools,
// for the AI agent step.
func (m *Manager) Chat(ctx context.Context, req nodes.ChatRequest) (nodes.ChatResponse, error) {
	p, info, err := m.Get(ctx, req.WorkspaceID, req.ProviderID)
	if err != nil {
		return nodes.ChatResponse{}, err
	}
	if len(req.Tools) > 0 && !llm.SupportsTools(p) {
		return nodes.ChatResponse{}, fmt.Errorf("%w: %s runs its own agent; choose an API provider (Anthropic, OpenAI, Ollama, NVIDIA or OpenAI-compatible such as llama.cpp)",
			nodes.ErrNoToolCalls, info.Kind)
	}
	max := req.MaxTokens
	if max <= 0 {
		max = 16000
	}
	r := llm.Request{Model: req.Model, System: req.System, MaxTokens: max, Effort: "low", Temperature: req.Temperature,
		Messages: toMessages(req.Messages)}
	for _, t := range req.Tools {
		r.Tools = append(r.Tools, llm.Tool{Name: t.Name, Description: t.Description, Schema: t.Schema})
	}
	resp, err := llm.Complete(ctx, p, r)
	if err != nil {
		return nodes.ChatResponse{}, err
	}
	if resp.StopReason == "refusal" {
		return nodes.ChatResponse{}, errors.New("the model declined this request")
	}
	out := nodes.ChatResponse{Text: resp.Message.Text(), StopReason: resp.StopReason}
	for _, part := range resp.Message.Parts {
		if part.Type == "tool_call" {
			args := part.Input
			if !json.Valid(args) {
				args = json.RawMessage("{}")
			}
			out.ToolCalls = append(out.ToolCalls, nodes.ToolCall{ID: part.ID, Name: part.Name, Arguments: args, Signature: part.Signature, Origin: part.Origin})
		}
	}
	return out, nil
}

// toMessages converts a step's conversation to provider messages. Tool
// results that follow one another travel in one user message, as Anthropic
// requires.
func toMessages(in []nodes.ChatMessage) []llm.Message {
	var out []llm.Message
	for _, m := range in {
		switch m.Role {
		case "assistant":
			msg := llm.Message{Role: "assistant"}
			if m.Text != "" {
				msg.Parts = append(msg.Parts, llm.Part{Type: "text", Text: m.Text})
			}
			for _, c := range m.ToolCalls {
				msg.Parts = append(msg.Parts, llm.Part{Type: "tool_call", ID: c.ID, Name: c.Name, Input: c.Arguments, Signature: c.Signature, Origin: c.Origin})
			}
			out = append(out, msg)
		case "tool":
			part := llm.Part{Type: "tool_result", ID: m.ToolCallID, Content: m.Text, IsError: m.IsError}
			if n := len(out); n > 0 && out[n-1].Role == "user" && len(out[n-1].Parts) > 0 && out[n-1].Parts[0].Type == "tool_result" {
				out[n-1].Parts = append(out[n-1].Parts, part)
			} else {
				out = append(out, llm.Message{Role: "user", Parts: []llm.Part{part}})
			}
		default:
			out = append(out, llm.Message{Role: "user", Parts: []llm.Part{{Type: "text", Text: m.Text}}})
		}
	}
	return out
}
