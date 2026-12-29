package ctl

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

// request is something the assistant stopped to ask a person. What it has
// depends on its kind.
type request map[string]any

func (r request) text(key string) string { s, _ := r[key].(string); return s }
func (r request) id() string             { return r.text("id") }
func (r request) kind() string           { return r.text("kind") }

// answered is the command that answers it.
func (r request) answered() string {
	const of = "capiflow assistant interactions "
	switch r.kind() {
	case "question":
		command := of + "answer " + r.id()
		for _, q := range r.questions() {
			command += fmt.Sprintf(" --answer %v=...", q["id"])
		}
		return command
	case "credential":
		return of + "approve " + r.id() + " --connection NAME (or reject)"
	}
	return of + "approve " + r.id() + " (or reject)"
}

func (r request) questions() []map[string]any {
	list, _ := r["questions"].([]any)
	var out []map[string]any
	for _, q := range list {
		if m, ok := q.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// asks says in a line what the assistant waits for.
func (r request) asks() string {
	if wf, _ := r["workflow"].(map[string]any); wf != nil { // the workspace's assistant says which one
		return fmt.Sprintf("workflow %q: ", wf["name"]) + r.asksFor()
	}
	return r.asksFor()
}

func (r request) asksFor() string {
	switch r.kind() {
	case "question":
		var parts []string
		for _, q := range r.questions() {
			parts = append(parts, fmt.Sprintf("%v: %v", q["id"], q["question"]))
		}
		return strings.Join(parts, " | ")
	case "credential":
		return fmt.Sprintf("needs a %s connection: %s", r.text("credentialType"), r.text("reason"))
	case "table":
		return fmt.Sprintf("wants to delete columns of the table %s, with what its %v rows hold in them: %s", r.text("table"), r["rows"], listed(r["columns"]))
	case "run":
		asks := fmt.Sprintf("wants to run risky steps (%s risk): %s", r.text("risk"), listed(r["nodes"]))
		if answers := toldAnswers(r["answers"]); answers != "" {
			asks += "; in this test the assistant answers " + answers
		}
		return asks
	}
	var parts []string
	if s := r.text("summary"); s != "" {
		parts = append(parts, s)
	}
	steps, _ := r["steps"].(map[string]any)
	for _, k := range []string{"added", "changed", "removed"} {
		if names := listed(steps[k]); names != "" {
			parts = append(parts, k+": "+names)
		}
	}
	return dash(strings.Join(parts, "; "))
}

// toldAnswers says how the assistant ends the pauses of a test: nobody else is
// asked at those steps.
func toldAnswers(v any) string {
	words := map[string]string{"call": "the call arrives", "timeout": "the time runs out"}
	list, _ := v.([]any)
	var out []string
	for _, a := range list {
		m, _ := a.(map[string]any)
		answer, _ := m["answer"].(string)
		if w := words[answer]; w != "" {
			answer = w
		}
		out = append(out, fmt.Sprintf("%v (%s)", m["step"], answer))
	}
	return strings.Join(out, ", ")
}

func listed(v any) string {
	list, _ := v.([]any)
	names := make([]string, 0, len(list))
	for _, n := range list {
		names = append(names, fmt.Sprint(n))
	}
	return strings.Join(names, ", ")
}

func interactionsCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "interactions " + forWorkflow,
		Aliases: []string{"interaction", "asks"},
		Short:   "What the assistant waits for you to say: list, approve, reject or answer it",
		Long: `While it works, the assistant may stop and ask: to approve a change, to run steps
that have effects outside, to answer a question, or for a connection. What it asks
waits on the server for up to 30 minutes, to be answered here or in the panel.

Without a word it lists what the assistant of the workspace asks; with the name of
a workflow, what that workflow's does.`,
		Example: `  capiflow assistant interactions
  capiflow assistant interactions "Daily report"
  capiflow assistant interactions approve 0193b1...
  capiflow assistant interactions reject 0193b1... -m "keep the old address"
  capiflow assistant interactions answer 0193b1... --answer format=csv --answer day=monday`,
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
			if len(conv.Pending) == 0 && !forPrograms(output) {
				fmt.Println("The assistant waits for nothing in this conversation.")
				return nil
			}
			return render(output, conv.Pending, func(t *table) {
				t.head("ID", "KIND", "WAITS FOR")
				for _, r := range conv.Pending {
					t.row(r.id(), r.kind(), r.asks())
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(interactionAnswerCmd("approve"), interactionAnswerCmd("reject"), interactionAnswerCmd("answer"))
	return cmd
}

func interactionAnswerCmd(verb string) *cobra.Command {
	var message, connection string
	var answers []string
	says := map[string]struct{ short, example string }{
		"approve": {"Approve a change, a run or the use of a connection", `  capiflow assistant interactions approve 0193b1...
  capiflow assistant interactions approve 0193b1... --connection "Team chat"`},
		"reject": {"Reject what it asks, and tell it why", `  capiflow assistant interactions reject 0193b1... -m "keep the old address"`},
		"answer": {"Answer its questions", `  capiflow assistant interactions answer 0193b1... --answer format=csv
  capiflow assistant interactions answer 0193b1... --answer day=monday --answer day=friday`},
	}[verb]
	cmd := &cobra.Command{
		Use:     verb + " ID",
		Short:   says.short,
		Example: says.example,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			given := map[string]any{}
			for _, pair := range answers {
				k, v, ok := strings.Cut(pair, "=")
				if !ok {
					return fmt.Errorf("%q: use --answer ID=VALUE", pair)
				}
				switch before := given[k].(type) {
				case nil:
					given[k] = v
				case string:
					given[k] = []string{before, v}
				case []string:
					given[k] = append(before, v)
				}
			}
			if verb == "answer" && len(given) == 0 {
				return errors.New("give at least one --answer ID=VALUE")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			if connection != "" {
				found, err := c.connection(cmd.Context(), connection)
				if err != nil {
					return err
				}
				given["credentialId"] = found.ID
			}
			body := map[string]any{"approved": verb != "reject", "message": message}
			if len(given) > 0 {
				body["answers"] = given
			}
			err = c.Do(cmd.Context(), "POST", c.ws("/interactions/"+url.PathEscape(args[0])), body, nil)
			var refused *APIError
			switch {
			case errors.As(err, &refused) && refused.Status == http.StatusNotFound:
				return errors.New("nothing with this id waits for an answer: it was answered, or its time ran out")
			case err != nil:
				return err
			}
			fmt.Println("Sent.")
			return nil
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "a note for the assistant")
	if verb != "reject" {
		cmd.Flags().StringArrayVar(&answers, "answer", nil, "ID=VALUE, the answer to a question (repeat; twice the same ID: several choices)")
	}
	if verb == "approve" {
		cmd.Flags().StringVar(&connection, "connection", "", "the connection to give it, when it asks for one")
	}
	return cmd
}
