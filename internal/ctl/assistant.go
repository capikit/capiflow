package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// chat is the conversation a command talks to: the one of a workflow, or the
// one with the workspace's assistant, which the panel opens from every other
// screen.
type chat struct {
	path string
	// words name it in a command: "" for the workspace's.
	words string
}

// chat finds a conversation by the name or id of its workflow; "" and "-" are
// the workspace's.
func (c *Client) chat(ctx context.Context, ref string) (chat, error) {
	if ref == "" || ref == "-" {
		return chat{path: "/assistant/conversation"}, nil
	}
	w, err := c.workflow(ctx, ref)
	if err != nil {
		return chat{}, err
	}
	return chat{path: workflowPath(w.ID) + "/conversation", words: " " + quoted(w.Name)}, nil
}

type conversation struct {
	Messages  []domain.Message `json:"messages"`
	Busy      bool             `json:"busy"`
	Pending   []request        `json:"pending"`
	LastError string           `json:"lastError"`
	// Turns are the assistant's last stretches of work, the newest first.
	Turns []domain.AgentTurn `json:"turns"`
}

func (c *Client) conversation(ctx context.Context, at chat) (conversation, error) {
	var conv conversation
	return conv, c.Do(ctx, "GET", c.ws(at.path), nil, &conv)
}

// forWorkflow is how the commands of the assistant say which conversation.
const forWorkflow = "[WORKFLOW]"

func assistantCmd() *cobra.Command {
	var output string
	var last int
	cmd := &cobra.Command{
		Use:     "assistant " + forWorkflow,
		Aliases: []string{"chat"},
		Short:   "The AI assistant: ask it to build or change something, read what it said, answer it",
		Long: `Shows a conversation with the assistant. Without a word it is yours with the
assistant of the workspace, the one the panel opens from any screen: it makes
workflows, tables and apps. With the name of a workflow it is that workflow's, the
one its editor shows.`,
		Example: `  capiflow assistant
  capiflow assistant ask "Every day at 9, keep the dollar rate in a table"
  capiflow assistant "Daily report"
  capiflow assistant ask "Daily report" "Also send the euro rate"
  capiflow assistant interactions "Daily report"     # what it waits for
  capiflow assistant stop "Daily report"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			at, err := c.chat(cmd.Context(), strings.Join(args, ""))
			if err != nil {
				return err
			}
			conv, err := c.conversation(cmd.Context(), at)
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, conv, nil)
			}
			messages := conv.Messages
			if last > 0 && len(messages) > last {
				messages = messages[len(messages)-last:]
			}
			if len(conv.Messages) == 0 {
				fmt.Printf("Nothing was said yet. Begin with: capiflow assistant ask%s MESSAGE\n", at.words)
			}
			printMessages(messages)
			printTroubledTurns(conv.Turns)
			switch {
			case len(conv.Pending) > 0: // busy too, but it does nothing until someone answers
				fmt.Printf("(the assistant waits for your answer to go on: capiflow assistant interactions%s)\n", at.words)
			case conv.Busy:
				fmt.Println("(the assistant is working)")
			}
			c.printWindow(cmd.Context(), at)
			return nil
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().IntVar(&last, "last", 20, "how many of the last messages (0: all)")
	cmd.AddCommand(assistantAskCmd(), interactionsCmd(),
		assistantActCmd("stop", "Stop the answer the assistant is working on", "/stop", "Stopped."),
		assistantActCmd("clear", "Forget a conversation (what was built stays)", "/clear", "Cleared."),
		assistantCompactCmd(), assistantCheckCmd())
	return cmd
}

// printWindow says how much of the model's context the conversation takes, when
// the server knows it.
func (c *Client) printWindow(ctx context.Context, at chat) {
	var is struct {
		Model     string `json:"model"`
		Used      int    `json:"used"`
		Window    int    `json:"window"`
		CompactAt int    `json:"compactAt"`
	}
	if c.Do(ctx, "GET", c.ws(at.path+"/context"), nil, &is) != nil || is.Window <= 0 {
		return // no AI provider, or one that does not say
	}
	fmt.Printf("Context (%s): about %d of %d tokens (%d%%); older messages are summarised at %d.\n",
		is.Model, is.Used, is.Window, is.Used*100/is.Window, is.CompactAt)
}

// messageText is what a message shows: its text, and a line for each tool used.
func messageText(m domain.Message) string {
	var parts []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Name    string `json:"name"`
		Hidden  bool   `json:"hidden"`
		Content string `json:"content"`
		IsError bool   `json:"isError"`
	}
	_ = json.Unmarshal(m.Parts, &parts)
	var out []string
	for _, p := range parts {
		switch {
		case p.Hidden:
		case p.Type == "text" && strings.TrimSpace(p.Text) != "":
			out = append(out, strings.TrimSpace(p.Text))
		case p.Type == "tool_call":
			out = append(out, "  · "+p.Name)
		case p.Type == "tool_result" && p.IsError:
			out = append(out, failedTool+p.Name+" failed: "+shorten(p.Content, 300))
		case p.Type == "summary":
			out = append(out, "[older messages summarised for the model]\n"+strings.TrimSpace(p.Text))
		}
	}
	return strings.Join(out, "\n")
}

// failedTool begins the line of a tool that failed.
const failedTool = "  ✗ "

func printMessages(list []domain.Message) {
	var day dayLine
	for _, m := range list {
		text := messageText(m)
		if text == "" {
			continue
		}
		role := m.Role
		if role == "user" && strings.HasPrefix(text, failedTool) {
			role = "tools" // a message of tool results only
		}
		day.print(m.CreatedAt)
		fmt.Printf("%s %s:\n%s\n\n", stamp(m.CreatedAt), role, text)
	}
}

// printTroubledTurns lists the turns that did not end well, the oldest first:
// when each stopped and why.
func printTroubledTurns(turns []domain.AgentTurn) {
	for i := len(turns) - 1; i >= 0; i-- {
		t := turns[i]
		at := t.StartedAt
		if t.EndedAt != nil {
			at = *t.EndedAt
		}
		switch t.Status {
		case domain.TurnFailed, domain.TurnInterrupted:
			fmt.Printf("(%s %s: the assistant stopped: %s)\n", dayName(at), stamp(at), t.Error)
		case domain.TurnStopped:
			fmt.Printf("(%s %s: stopped by a person)\n", dayName(at), stamp(at))
		}
	}
}

// assistantActCmd is a command that only names a conversation.
func assistantActCmd(verb, short, path, done string) *cobra.Command {
	return &cobra.Command{
		Use:   verb + " " + forWorkflow,
		Short: short,
		Example: fmt.Sprintf(`  capiflow assistant %[1]s
  capiflow assistant %[1]s "Daily report"`, verb),
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			at, err := c.chat(cmd.Context(), strings.Join(args, ""))
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(at.path+path), map[string]any{}, nil); err != nil {
				return err
			}
			fmt.Println(done)
			return nil
		},
	}
}

func assistantCompactCmd() *cobra.Command {
	var provider, model, focus string
	cmd := &cobra.Command{
		Use:   "compact " + forWorkflow,
		Short: "Summarise the older messages of a conversation, to free the model's context",
		Long: `Has the model write a summary of the older messages, which it reads from then on in
their place. The last messages stay word for word, and all of them stay visible.
The assistant does this by itself when a conversation comes near the model's limit.`,
		Example: `  capiflow assistant compact "Daily report"
  capiflow assistant compact "Daily report" --focus "the columns we agreed on"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			at, err := c.chat(cmd.Context(), strings.Join(args, ""))
			if err != nil {
				return err
			}
			body := map[string]any{"focus": focus, "model": model}
			if err := c.withProvider(cmd.Context(), body, provider); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(at.path+"/compact"), body, nil); err != nil {
				return err
			}
			fmt.Printf("Summarising. See it with: capiflow assistant%s\n", at.words)
			return nil
		},
	}
	providerFlags(cmd, &provider, &model)
	cmd.Flags().StringVar(&focus, "focus", "", "what the summary must keep in detail")
	return cmd
}

// providerFlags adds --provider and --model to a command that uses a model.
func providerFlags(cmd *cobra.Command, provider, model *string) {
	cmd.Flags().StringVar(provider, "provider", "", "the AI provider, by its name (default: the workspace's)")
	cmd.Flags().StringVar(model, "model", "", "the model (default: the provider's)")
}

// withProvider puts the AI provider named in a request; "" leaves the
// workspace's.
func (c *Client) withProvider(ctx context.Context, body map[string]any, name string) error {
	if name == "" {
		return nil
	}
	p, err := c.provider(ctx, name)
	body["providerId"] = p.ID
	return err
}

func assistantAskCmd() *cobra.Command {
	var mode, provider, model, effort string
	var noWait, replaceLast bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "ask " + forWorkflow + " MESSAGE",
		Short: "Send a message to the assistant and print its answer",
		Long: `Sends a message and waits for the assistant to finish, printing what it says. With
one text it goes to the assistant of the workspace, which builds what it is asked
for; with two, the first is the workflow the message is about.

It may stop to ask something: what it asks is printed with an id, to be answered
from another terminal with capiflow assistant interactions approve, reject or answer.

Modes: plan (it talks and proposes only), ask (each change waits for your approval)
and auto (it changes the draft by itself).`,
		Example: `  capiflow assistant ask "Every day at 9, keep the dollar rate in a table"
  capiflow assistant ask "Daily report" "Send it at 9 instead of 8"
  capiflow assistant ask "Daily report" "Tell me when it fails" --mode auto --no-wait
  capiflow assistant ask "Daily report" "Send it at 10, not 9" --replace-last`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, about, text := cmd.Context(), "", args[len(args)-1]
			if len(args) == 2 {
				about = args[0]
			}
			c, err := connect()
			if err != nil {
				return err
			}
			at, err := c.chat(ctx, about)
			if err != nil {
				return err
			}
			before, err := c.conversation(ctx, at)
			if err != nil {
				return err
			}
			body, sent := map[string]any{"text": text, "mode": mode, "model": model, "effort": effort, "timezone": localZone()}, len(before.Messages)
			if replaceLast {
				last := -1
				for i, m := range before.Messages {
					if m.Role == "user" {
						last = i
					}
				}
				if last < 0 {
					return errors.New("there is no message of yours to replace in this conversation")
				}
				body["replaceFrom"], sent = before.Messages[last].ID, last
			}
			if err := c.withProvider(ctx, body, provider); err != nil {
				return err
			}
			if err := c.Do(ctx, "POST", c.ws(at.path+"/messages"), body, nil); err != nil {
				return err
			}
			if noWait {
				fmt.Printf("Sent. Read the answer with: capiflow assistant%s\n", at.words)
				return nil
			}
			return c.listen(ctx, at, sent+1, timeout)
		},
	}
	cmd.Flags().StringVar(&mode, "mode", "", "plan, ask or auto (default: the server's)")
	providerFlags(cmd, &provider, &model)
	cmd.Flags().StringVar(&effort, "effort", "", "how much the model reasons: off, low, medium, high or max (default: high)")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "send it and return at once")
	cmd.Flags().BoolVar(&replaceLast, "replace-last", false, "put this message in the place of your last one: it and the answers after it leave the conversation")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long to wait for the answer")
	return cmd
}

// listen prints what the assistant says until it finishes: the messages after
// the first seen ones, and what it asks.
func (c *Client) listen(ctx context.Context, at chat, seen int, timeout time.Duration) error {
	asked, deadline := map[string]bool{}, time.Now().Add(timeout)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitEvery):
		}
		conv, err := c.conversation(ctx, at)
		if err != nil {
			return err
		}
		if len(conv.Messages) > seen {
			var said []domain.Message
			for _, m := range conv.Messages[seen:] {
				if m.Role == "assistant" {
					said = append(said, m)
				}
			}
			printMessages(said)
			seen = len(conv.Messages)
		}
		for _, r := range conv.Pending {
			if id := r.id(); !asked[id] {
				asked[id] = true
				fmt.Printf("The assistant waits for you (%s): %s\n  %s\n\n", r.kind(), r.asks(), r.answered())
			}
		}
		switch {
		case !conv.Busy && conv.LastError != "":
			return fmt.Errorf("the assistant stopped: %s", conv.LastError)
		case !conv.Busy:
			return nil
		case time.Now().After(deadline):
			return fmt.Errorf("the assistant is still working after %s; read what it says with: capiflow assistant%s", timeout, at.words)
		}
	}
}
