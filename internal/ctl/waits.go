package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// wait is a step of a run that is paused until somebody answers, a call comes
// or a date arrives.
type wait struct {
	ID          string         `json:"id"`
	ExecutionID string         `json:"executionId"`
	WorkflowID  string         `json:"workflowId"`
	NodeName    string         `json:"nodeName"`
	Kind        string         `json:"kind"` // approval, webhook or time
	Info        map[string]any `json:"info"`
	CreatedAt   time.Time      `json:"createdAt"`
	Deadline    *time.Time     `json:"deadline,omitempty"`
}

// asks is what it waits for, in a line.
func (w wait) asks() string {
	message, _ := w.Info["message"].(string)
	switch message = shorten(strings.Join(strings.Fields(message), " "), 60); {
	case message != "":
		return message
	case w.Kind == "webhook":
		return "a call"
	case w.Kind == "time" && w.Deadline != nil:
		return "until " + w.Deadline.Local().Format("2006-01-02 15:04")
	}
	return "-"
}

// goesOn is what it waits for and the command that makes it go on.
func (w wait) goesOn() string {
	switch {
	case w.Kind == "approval":
		return "waits for a person: capiflow execution wait approve " + w.ID + " (or reject)"
	case w.Kind == "webhook":
		return "waits for a call; to go on without it: capiflow execution wait resume " + w.ID
	case w.Deadline != nil:
		return "waits " + w.asks() + "; to go on now: capiflow execution wait resume " + w.ID
	}
	return "waits; to go on now: capiflow execution wait resume " + w.ID
}

// shorten cuts a text to at most n letters.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// waits lists the paused steps of the workspace, or of one execution.
func (c *Client) waits(ctx context.Context, execution string) ([]wait, error) {
	path := "/waits"
	if execution != "" {
		path += "?execution=" + url.QueryEscape(execution)
	}
	var list []wait
	return list, c.Do(ctx, "GET", c.ws(path), nil, &list)
}

// waitsFor says what a paused step waits for and how it goes on.
func (c *Client) waitsFor(ctx context.Context, execution, step string) string {
	list, _ := c.waits(ctx, execution) // who may not read it is told where to look
	for _, w := range list {
		if w.NodeName == step {
			return w.goesOn()
		}
	}
	return "waits: capiflow execution wait --execution " + execution
}

func waitCmd() *cobra.Command {
	var output, execution string
	cmd := &cobra.Command{
		Use:     "wait",
		Aliases: []string{"waits", "approvals"},
		Short:   "Runs that wait for an approval, a call or a date: list, approve, reject or resume them",
		Long: `A run pauses at the steps "Ask for approval" and "Wait". An approval is answered
on its page ({{ $execution.approvalUrl }}) or here. A wait for a call goes on when
its address is called ({{ $execution.resumeUrl }}), or here with resume, which also
ends a wait for a date before its time.`,
		Example: `  capiflow execution wait
  capiflow execution wait approve 0193b1... -m "ok, go ahead"
  capiflow execution wait reject 0193b1... -m "too expensive"
  capiflow execution wait resume 0193b1... --data code=123`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.waits(cmd.Context(), execution)
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, list, nil)
			}
			if len(list) == 0 {
				fmt.Println("No run waits for anything.")
				return nil
			}
			names, err := c.workflowNames(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("ID", "KIND", "WORKFLOW", "STEP", "SINCE", "WAITS FOR", "EXECUTION")
				for _, w := range list {
					t.row(w.ID, w.Kind, names.Name(w.WorkflowID), w.NodeName, ago(w.CreatedAt), w.asks(), w.ExecutionID)
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&execution, "execution", "", "only the waits of this execution")
	cmd.AddCommand(waitAnswerCmd("approve"), waitAnswerCmd("reject"), waitAnswerCmd("resume"))
	return cmd
}

func waitAnswerCmd(verb string) *cobra.Command {
	var comment string
	var data []string
	says := map[string]struct{ short, example string }{
		"approve": {`Approve what a step "Ask for approval" asks`, `  capiflow execution wait approve 0193b1... -m "ok, go ahead"`},
		"reject":  {`Reject what a step "Ask for approval" asks`, `  capiflow execution wait reject 0193b1... -m "too expensive"`},
		"resume": {"Go on without the call or the date a step waits for", `  capiflow execution wait resume 0193b1...
  capiflow execution wait resume 0193b1... --data code=123   # what the call would bring`},
	}[verb]
	cmd := &cobra.Command{
		Use:     verb + " ID",
		Short:   says.short,
		Example: says.example,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{"decision": map[string]string{"approve": "approved", "reject": "rejected"}[verb], "comment": comment}
			if verb == "resume" {
				given, err := keyValues(data, true)
				if err != nil {
					return err
				}
				body = map[string]any{"data": given}
			}
			c, err := connect()
			if err != nil {
				return err
			}
			err = c.Do(cmd.Context(), "POST", c.ws("/waits/"+url.PathEscape(args[0])), body, nil)
			var refused *APIError
			switch {
			case errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusConflict):
				return errors.New("no step with this id is waiting: it was answered, its time ran out or it was stopped (capiflow execution wait lists those that are)")
			case err != nil:
				return err
			}
			fmt.Println("Sent.")
			return nil
		},
	}
	if verb == "resume" {
		cmd.Flags().StringArrayVar(&data, "data", nil, "KEY=VALUE the step returns (repeat)")
	} else {
		cmd.Flags().StringVarP(&comment, "message", "m", "", "a written answer")
	}
	return cmd
}
