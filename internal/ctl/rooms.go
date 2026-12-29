package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// Rooms, where people and several AI agents discuss. Kept small: list, show,
// create, say, log and delete. Agents, tasks and decisions change in the panel,
// or through the API (capiflow api rooms).

// room is one as a list has it.
type room struct {
	domain.Room
	WorkflowName string   `json:"workflowName,omitempty"`
	Agents       []string `json:"agents"`
	Busy         bool     `json:"busy"`
}

func roomPath(id string) string { return "/rooms/" + url.PathEscape(id) }

// room finds one by its name or id.
func (c *Client) room(ctx context.Context, ref string) (room, error) {
	var list []room
	if err := c.Do(ctx, "GET", c.ws("/rooms"), nil, &list); err != nil {
		return room{}, err
	}
	return named(list, ref, kindOfThing{"room", "rooms", "capiflow room"},
		func(r room) (string, []string) { return r.ID, []string{r.Name} })
}

func roomCmd() *cobra.Command {
	var output, workflowName string
	cmd := &cobra.Command{
		Use:     "room",
		Aliases: []string{"rooms"},
		Short:   "Rooms, where people and several AI agents discuss: list, create, write in one, read it",
		Long: `Lists the rooms. A room is a discussion of the workspace's people and several AI
agents, each with a name, a model and an instruction. "@Name" in a message calls that
agent, "@all" every one; a message without @ calls every agent once, or nobody, as
the room says. In a room of the workspace agents only talk. In the room of a workflow
(--workflow) they work on it when asked, and each change waits for an approval.`,
		Example: `  capiflow room
  capiflow room create Product --agent Writer=Claude --agent Critic=Local:qwen3
  capiflow room say Product "How do we make the orders simpler?"
  capiflow room say Product "@Critic what can go wrong with that?"
  capiflow room log Product --last 10
  capiflow room create --workflow Orders --agent Helper=Claude`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			path := c.ws("/rooms")
			if workflowName != "" {
				w, err := c.workflow(cmd.Context(), workflowName)
				if err != nil {
					return err
				}
				path += "?workflow=" + url.QueryEscape(w.ID)
			}
			var list []room
			if err := c.Do(cmd.Context(), "GET", path, nil, &list); err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "WORKFLOW", "AGENTS", "ANSWERING", "CHANGED")
				for _, r := range list {
					t.row(r.Name, dash(r.WorkflowName), dash(strings.Join(r.Agents, ", ")), yesNo(r.Busy), ago(r.UpdatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&workflowName, "workflow", "", "only the room of this workflow")
	cmd.AddCommand(roomShowCmd(), roomCreateCmd(), roomSayCmd(), roomLogCmd(), roomDeleteCmd())
	return cmd
}

func roomShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "show ROOM",
		Short:   "Show a room: its agents, its decisions and its tasks",
		Example: `  capiflow room show Product`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			found, err := c.room(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var whole struct {
				Room         domain.Room              `json:"room"`
				Participants []domain.RoomParticipant `json:"participants"`
				Tasks        []domain.RoomTask        `json:"tasks"`
				Decisions    []domain.RoomMessage     `json:"decisions"`
				Busy         bool                     `json:"busy"`
				CanManage    bool                     `json:"canManage"`
			}
			if err := c.Do(cmd.Context(), "GET", c.ws(roomPath(found.ID)), nil, &whole); err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, whole, nil)
			}
			providers, err := c.providers(cmd.Context())
			if err != nil {
				return err
			}
			names := domain.Names{What: "provider"}
			for _, p := range providers {
				names.Add(p.ID, p.Name)
			}
			fmt.Printf("%s (without @, %s answers)\n\nAgents:\n", whole.Room.Name, whole.Room.PlainCalls)
			agents, t := map[string]string{}, newTable()
			t.head("NAME", "PROVIDER", "MODEL", "INSTRUCTION")
			for _, p := range whole.Participants {
				agents[p.ID] = p.Name
				t.row("@"+p.Name, names.Name(p.ProviderID), dash(p.Model), dash(oneLine(p.Instruction, 60)))
			}
			t.flush()
			if len(whole.Decisions) > 0 {
				fmt.Println("\nDecisions:")
				for _, d := range whole.Decisions {
					fmt.Printf("  - [%s] %s\n", d.AuthorName, oneLine(d.Text, 100))
				}
			}
			if len(whole.Tasks) > 0 {
				fmt.Println("\nTasks:")
				for _, task := range whole.Tasks {
					fmt.Printf("  - %s, %s: %s\n", agents[task.AssigneeID], task.State, oneLine(task.Scope, 80))
				}
			}
			if whole.Busy {
				fmt.Println("\n(the agents are answering)")
			}
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

// agentsOf reads the agents of a new room, written as Name=Provider or
// Name=Provider:model.
func (c *Client) agentsOf(ctx context.Context, written []string) ([]map[string]any, error) {
	list := []map[string]any{}
	for _, a := range written {
		name, spec, _ := strings.Cut(a, "=")
		providerName, model, _ := strings.Cut(spec, ":")
		if name == "" || providerName == "" {
			return nil, fmt.Errorf("--agent %q: write it as Name=Provider or Name=Provider:model", a)
		}
		p, err := c.provider(ctx, providerName)
		if err != nil {
			return nil, err
		}
		list = append(list, map[string]any{"name": name, "providerId": p.ID, "model": model})
	}
	return list, nil
}

func roomCreateCmd() *cobra.Command {
	var agents []string
	var plain, workflowName string
	cmd := &cobra.Command{
		Use:   "create NAME | create --workflow WORKFLOW",
		Short: "Create a room with its agents",
		Long: `Creates a room. Each --agent is Name=Provider or Name=Provider:model, where the
provider is one of the workspace (capiflow provider).

With --workflow it is the workflow's own room, named after it: there is one per
workflow, made the first time, and the agents are added only then.`,
		Example: `  capiflow room create Product --agent Writer=Claude --agent Critic=Local:qwen3
  capiflow room create Team --agent Helper=Claude --without-at nobody
  capiflow room create --workflow Orders --agent Helper=Claude`,
		Args: func(cmd *cobra.Command, args []string) error {
			if workflowName != "" {
				return cobra.NoArgs(cmd, args)
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.agentsOf(cmd.Context(), agents)
			if err != nil {
				return err
			}
			body, did := map[string]any{"plainCalls": plain, "participants": list}, "Created room"
			if workflowName != "" {
				w, err := c.workflow(cmd.Context(), workflowName)
				if err != nil {
					return err
				}
				body["workflowId"], did = w.ID, "The room of the workflow is"
			} else {
				body["name"] = args[0]
			}
			var out struct {
				Room domain.Room `json:"room"`
			}
			if err := c.Do(cmd.Context(), "POST", c.ws("/rooms"), body, &out); err != nil {
				return err
			}
			fmt.Printf("%s %q (%s).\n", did, out.Room.Name, out.Room.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&workflowName, "workflow", "", "open this workflow's own room")
	cmd.Flags().StringArrayVar(&agents, "agent", nil, "an agent: Name=Provider or Name=Provider:model (repeat)")
	cmd.Flags().StringVar(&plain, "without-at", domain.RoomPlainEveryone, "who answers a message without @: everyone or nobody")
	return cmd
}

func roomSayCmd() *cobra.Command {
	var replyTo string
	var accept, noWait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "say ROOM MESSAGE",
		Short: "Write in a room and print the agents' answers",
		Long: `Writes a message in a room and waits for the answers it called for. Before what is in
the room goes to an AI provider for the first time, the server asks you to agree: run
the command again with --accept-providers.`,
		Example: `  capiflow room say Product "How do we make the orders simpler?" --accept-providers
  capiflow room say Product "@Critic what do you think of the idea of @Writer?"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			r, err := c.room(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var out struct {
				Answers []domain.RoomMessage `json:"answers"`
			}
			body := map[string]any{"text": args[1], "replyTo": replyTo, "acknowledge": accept}
			err = c.Do(cmd.Context(), "POST", c.ws(roomPath(r.ID)+"/messages"), body, &out)
			var refused *APIError
			switch {
			case errors.As(err, &refused) && refused.Code == "acknowledge":
				return fmt.Errorf("%w; to agree, run it again with --accept-providers", err)
			case err != nil:
				return err
			case len(out.Answers) == 0:
				fmt.Println("Sent. No agent was called.")
				return nil
			case noWait:
				fmt.Printf("Sent. Read the answers with: capiflow room log %s\n", quoted(r.Name))
				return nil
			}
			return c.hearAnswers(cmd.Context(), r, out.Answers, timeout)
		},
	}
	cmd.Flags().StringVar(&replyTo, "reply-to", "", "the id of the message this one answers (an agent's: only that agent answers)")
	cmd.Flags().BoolVar(&accept, "accept-providers", false, "agree that what is in the room goes to the AI providers it calls")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "send it and return at once")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "how long to wait for the answers")
	return cmd
}

// hearAnswers prints the answers of the agents as each is ready.
func (c *Client) hearAnswers(ctx context.Context, r room, answers []domain.RoomMessage, timeout time.Duration) error {
	waiting, deadline := map[string]bool{}, time.Now().Add(timeout)
	for _, a := range answers {
		waiting[a.ID] = true
	}
	for len(waiting) > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(waitEvery):
		}
		page, err := c.roomMessages(ctx, r.ID, 100)
		if err != nil {
			return err
		}
		for _, m := range page {
			if waiting[m.ID] && m.State != domain.RoomThinking {
				delete(waiting, m.ID)
				printRoomMessage(m)
			}
		}
		if len(waiting) > 0 && time.Now().After(deadline) {
			return fmt.Errorf("the agents are still answering after %s; read what they say with: capiflow room log %s", timeout, quoted(r.Name))
		}
	}
	return nil
}

// roomMessages are the last messages of a room, in order.
func (c *Client) roomMessages(ctx context.Context, id string, last int) ([]domain.RoomMessage, error) {
	var page struct {
		Messages []domain.RoomMessage `json:"messages"`
	}
	return page.Messages, c.Do(ctx, "GET", c.ws(fmt.Sprintf("%s/messages?limit=%d", roomPath(id), last)), nil, &page)
}

// mostMessages is how many messages the server sends at once.
const mostMessages = 500

func roomLogCmd() *cobra.Command {
	var output string
	var last int
	cmd := &cobra.Command{
		Use:     "log ROOM",
		Aliases: []string{"logs"},
		Short:   "Print the last messages of a room, with who wrote each",
		Example: `  capiflow room log Product --last 10`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			r, err := c.room(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if last <= 0 || last > mostMessages {
				last = mostMessages
			}
			list, err := c.roomMessages(cmd.Context(), r.ID, last)
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, list, nil)
			}
			if len(list) == 0 {
				fmt.Printf("Nobody wrote in it yet. Begin with: capiflow room say %s MESSAGE\n", quoted(r.Name))
			}
			var day dayLine
			for _, m := range list {
				day.print(m.CreatedAt)
				printRoomMessage(m)
			}
			return nil
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().IntVar(&last, "last", 30, fmt.Sprintf("how many of the last messages (0: the last %d)", mostMessages))
	return cmd
}

func printRoomMessage(m domain.RoomMessage) {
	who := m.AuthorName
	if m.AuthorKind == domain.RoomAuthorAgent {
		who = "@" + m.AuthorName
		if m.Model != "" {
			who += " (" + m.Model + ")"
		}
		if m.State != domain.RoomAnswered {
			who += " [" + m.State + "]"
		}
	}
	if m.Decision {
		who += " [decision]"
	}
	fmt.Printf("%s  %s  %s\n", stamp(m.CreatedAt), who, m.ID)
	text := m.Text
	if m.Error != "" {
		text = strings.TrimSpace(text + "\n(" + m.Error + ")")
	}
	if text != "" {
		fmt.Println("  " + strings.ReplaceAll(text, "\n", "\n  "))
	}
	fmt.Println()
}

func roomDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete ROOM",
		Short: "Delete a room with its messages and tasks",
		Long: `Deletes a room for good, with its messages, its decisions and its tasks. Who created
it can, and the administrators of the workspace.`,
		Example: `  capiflow room delete Product --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			r, err := c.room(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "the room", r.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(roomPath(r.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted room %q.\n", r.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}

// oneLine is a text without its line breaks, cut to n letters.
func oneLine(s string, n int) string { return shorten(strings.Join(strings.Fields(s), " "), n) }
