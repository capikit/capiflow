package ctl

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// execution is a run of a workflow, as a list has it; one asked for alone also
// has its steps.
type execution struct {
	ID           string            `json:"id"`
	WorkflowID   string            `json:"workflowId"`
	WorkflowName string            `json:"workflowName,omitempty"`
	Status       domain.ExecStatus `json:"status"`
	Mode         domain.ExecMode   `json:"mode"`
	Error        string            `json:"error,omitempty"`
	CreatedAt    time.Time         `json:"createdAt"`
	StartedAt    *time.Time        `json:"startedAt"`
	FinishedAt   *time.Time        `json:"finishedAt"`
	NodeRuns     []domain.NodeRun  `json:"nodeRuns,omitempty"`
	// Check: it changed nothing, and Plan is what it would change.
	Check bool              `json:"check,omitempty"`
	Plan  []domain.PlanStep `json:"plan,omitempty"`
}

// took is how long it ran, or has been running.
func (ex execution) took() string {
	if ex.StartedAt == nil {
		return "-"
	}
	end := time.Now()
	if ex.FinishedAt != nil {
		end = *ex.FinishedAt
	}
	return lasted(end.Sub(*ex.StartedAt))
}

func (c *Client) execution(ctx context.Context, id string) (execution, error) {
	var ex execution
	return ex, c.Do(ctx, "GET", c.ws("/executions/"+url.PathEscape(id)), nil, &ex)
}

// executions lists the last ones, the newest first.
func (c *Client) executions(ctx context.Context, q url.Values) ([]execution, error) {
	var list []execution
	return list, c.Do(ctx, "GET", c.ws("/executions?"+q.Encode()), nil, &list)
}

// statuses are what an execution may be, in the order of its life.
var statuses = []string{"queued", "running", "waiting", "success", "error", "canceled"}

func executionCmd() *cobra.Command {
	var output, workflowName, status string
	var failed bool
	var limit int
	cmd := &cobra.Command{
		Use:     "execution",
		Aliases: []string{"executions", "exec"},
		Short:   "Runs of the workflows: list, show, follow and stop them, and answer those that wait",
		Long: `Lists the last executions, the newest first. Each has an id: the commands show,
logs and stop take it.`,
		Example: `  capiflow execution
  capiflow execution --failed
  capiflow execution --workflow "Daily report" --limit 5
  capiflow execution --status running
  capiflow execution logs 0193a7c2-...
  capiflow execution stop 0193a7c2-...`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			switch {
			case failed && status != "" && status != string(domain.StatusError):
				return errors.New("use --failed or --status, not both")
			case failed:
				status = string(domain.StatusError)
			case status != "" && !slices.Contains(statuses, status):
				return fmt.Errorf("no execution is %q: --status takes %s", status, strings.Join(statuses, ", "))
			}
			c, err := connect()
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			if status != "" {
				q.Set("status", status)
			}
			if workflowName != "" {
				w, err := c.workflow(cmd.Context(), workflowName)
				if err != nil {
					return err
				}
				q.Set("workflowId", w.ID)
			}
			list, err := c.executions(cmd.Context(), q)
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("ID", "WORKFLOW", "STATUS", "STARTED BY", "WHEN", "TOOK")
				for _, ex := range list {
					t.row(ex.ID, dash(ex.WorkflowName), string(ex.Status), string(ex.Mode), ago(ex.CreatedAt), ex.took())
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&workflowName, "workflow", "", "only the executions of this workflow")
	cmd.Flags().BoolVar(&failed, "failed", false, "only those that failed (the same as --status error)")
	cmd.Flags().StringVar(&status, "status", "", "only those that are "+strings.Join(statuses[:len(statuses)-1], ", ")+" or "+statuses[len(statuses)-1])
	cmd.Flags().IntVar(&limit, "limit", 20, "most executions to list (200 at most)")
	cmd.AddCommand(executionShowCmd(), executionLogsCmd(), executionStopCmd(), waitCmd())
	return cmd
}

func executionShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "show ID",
		Short: "Show an execution whole: what each step received and returned",
		Example: `  capiflow execution show 0193a7c2-...
  capiflow execution show 0193a7c2-... -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			ex, err := c.execution(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, ex, nil)
			}
			printExecution(ex, "", true)
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func executionLogsCmd() *cobra.Command {
	var follow bool
	var step, output string
	cmd := &cobra.Command{
		Use:   "logs ID",
		Short: "Show how each step of an execution went, one line each, or one step whole",
		Example: `  capiflow execution logs 0193a7c2-...
  capiflow execution logs 0193a7c2-... -f               # follow it until it ends
  capiflow execution logs 0193a7c2-... --step "Get the rate"`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var ex execution
			if follow {
				ex, err = c.follow(cmd.Context(), args[0], 24*time.Hour, !forPrograms(output))
			} else {
				ex, err = c.execution(cmd.Context(), args[0])
			}
			switch {
			case err != nil:
				return err
			case forPrograms(output):
				return render(output, ex, nil)
			case follow && step == "":
				printEnd(ex)
			default:
				printExecution(ex, step, step != "")
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "follow the execution until it ends")
	cmd.Flags().StringVar(&step, "step", "", "show what this step received and returned, whole")
	outputFlag(cmd, &output)
	return cmd
}

func executionStopCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "stop ID",
		Short:   "Stop an execution that is running or waiting",
		Example: `  capiflow execution stop 0193a7c2-...`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var out struct {
				Stopped bool `json:"stopped"`
			}
			if err := c.Do(cmd.Context(), "POST", c.ws("/executions/"+url.PathEscape(args[0])+"/stop"), map[string]any{}, &out); err != nil {
				return err
			}
			if !out.Stopped {
				fmt.Println("The execution was not running.")
				return nil
			}
			fmt.Printf("Stopped execution %s.\n", args[0])
			return nil
		},
	}
}

func workflowRunCmd() *cobra.Command {
	var data, dataFile, from, upTo, output string
	var noWait, check bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "run NAME",
		Short: "Run a workflow and show how each step goes",
		Long: `Runs the draft of a workflow, as the Run button of the panel does, waits for it to
end and shows each step. The command fails when the execution does, so a script
notices. What the trigger would receive comes from --data or --data-file.

To try one step, --up-to runs what leads to it and stops there; --from begins
with it, going on from what the steps before it gave the last time they ran.

With --check nothing is changed: the steps that only read run as usual, those that
write rows, send e-mails, make HTTP calls or ask something of a capibox say what
they would do, and the other steps with effects are not run. The answer is that
plan, not a result.`,
		Example: `  capiflow workflow run "Daily report"
  capiflow workflow run "New customer" --data '{"email": "ana@example.com"}'
  capiflow workflow run Import --data-file input.json --no-wait
  capiflow workflow run "New customer" --up-to "Find the address"
  capiflow workflow run "New customer" --check        # what it would change`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body := map[string]any{}
			switch {
			case data != "" && dataFile != "":
				return errors.New("use --data or --data-file, not both")
			case dataFile != "":
				b, err := readInput(dataFile)
				if err != nil {
					return err
				}
				data = string(b)
			}
			if data != "" {
				var trigger map[string]any
				if err := json.Unmarshal([]byte(data), &trigger); err != nil {
					return fmt.Errorf("what the trigger receives must be a JSON object: %w", err)
				}
				body["triggerData"] = trigger
			}
			if check {
				body["check"] = true
			}
			if from != "" {
				body["startNode"] = from
			}
			if upTo != "" {
				body["upTo"] = upTo
			}
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var started struct {
				ExecutionID string `json:"executionId"`
			}
			if err := c.Do(cmd.Context(), "POST", c.ws(workflowPath(w.ID)+"/run"), body, &started); err != nil {
				return err
			}
			if noWait {
				fmt.Println(started.ExecutionID)
				return nil
			}
			fmt.Fprintf(stderr, "Running %q (execution %s)\n", w.Name, started.ExecutionID)
			ex, err := c.follow(cmd.Context(), started.ExecutionID, timeout, !forPrograms(output))
			switch {
			case err != nil:
				return err
			case forPrograms(output):
				err = render(output, ex, nil)
			case ex.Check:
				printPlan(ex)
			default:
				printResult(ex)
			}
			if err == nil && ex.Status != domain.StatusSuccess {
				err = fmt.Errorf("the execution ended with %s", ex.Status)
			}
			return err
		},
	}
	cmd.Flags().StringVar(&data, "data", "", "what the trigger receives, a JSON object")
	cmd.Flags().StringVar(&dataFile, "data-file", "", "a file with what the trigger receives (- for standard input)")
	cmd.Flags().StringVar(&from, "from", "", "the step to begin with, by its name")
	cmd.Flags().StringVar(&upTo, "up-to", "", "the last step to run, by its name")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "start it, print the id of the execution and return")
	cmd.Flags().BoolVar(&check, "check", false, "change nothing, and show what the run would change")
	cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Minute, "how long to wait for it to end")
	outputFlag(cmd, &output)
	return cmd
}

// follow looks at an execution until it ends. With show it tells of each step
// as it ends and, when one waits for somebody, how it is answered.
func (c *Client) follow(ctx context.Context, id string, timeout time.Duration, show bool) (execution, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	left := fmt.Errorf("stopped waiting; it may still be running: capiflow execution logs %s -f", id)
	said := map[string]int{} // by step, how many of its runs were told: a loop runs one many times
	for {
		ex, err := c.execution(ctx, id)
		if err != nil && ctx.Err() != nil {
			return ex, left
		}
		if err != nil {
			return ex, err
		}
		if show {
			c.tellSteps(ctx, ex, said)
		}
		if ex.Status.Finished() {
			return ex, nil
		}
		select {
		case <-ctx.Done():
			return ex, left
		case <-time.After(waitEvery / 2):
		}
	}
}

// tellSteps tells of the steps that ended, or began to wait, since the last
// time.
func (c *Client) tellSteps(ctx context.Context, ex execution, said map[string]int) {
	ended := map[string]int{}
	for _, r := range ex.NodeRuns {
		if r.Status.Finished() || r.Status == domain.StatusSkipped {
			if ended[r.NodeName]++; ended[r.NodeName] > said[r.NodeName] {
				said[r.NodeName]++
				if ex.Check {
					r.Error = "" // the plan, under the steps, says it
				}
				fmt.Fprintln(stderr, stepLine(r))
			}
			continue
		}
		at := fmt.Sprintf("%s\x00%d", r.NodeName, ended[r.NodeName])
		if r.Status == domain.StatusWaiting && said[at] == 0 {
			said[at]++
			fmt.Fprintf(stderr, "  %s %-32s %s\n", mark(r.Status), r.NodeName, c.waitsFor(ctx, ex.ID, r.NodeName))
		}
	}
}

func mark(s domain.ExecStatus) string {
	switch s {
	case domain.StatusSuccess:
		return "ok  "
	case domain.StatusError:
		return "FAIL"
	case domain.StatusSkipped:
		return "skip"
	case domain.StatusCanceled:
		return "stop"
	case domain.StatusWaiting:
		return "wait"
	}
	return "... "
}

// onlyChecked says that a step of a check run did not do its work, and how it is
// marked ("" for one that ran: it only reads, or had nothing to change).
func onlyChecked(r domain.NodeRun) (marked, why string) {
	switch {
	case r.Error != "":
	case r.Check == domain.CheckSkipped:
		return "skip", "not run: it cannot say what it would change"
	case r.Check == domain.CheckPlanned && wouldChange(r):
		return "plan", "not done: a check changes nothing"
	}
	return "", ""
}

func wouldChange(r domain.NodeRun) bool {
	for _, items := range r.Output {
		for _, it := range items {
			if it["changed"] == true {
				return true
			}
		}
	}
	return false
}

func stepTook(r domain.NodeRun) string { return lasted(time.Duration(r.DurationMs) * time.Millisecond) }

// stepLine is a step that ended, in one line, and its error under it.
func stepLine(r domain.NodeRun) string {
	if marked, why := onlyChecked(r); why != "" {
		return fmt.Sprintf("  %s %-32s %s", marked, r.NodeName, why)
	}
	items := 0
	for _, out := range r.Output {
		items += len(out)
	}
	line := fmt.Sprintf("  %s %-32s %6s  %s", mark(r.Status), r.NodeName, stepTook(r), plural(items, "item", "items"))
	if r.Error != "" {
		line += "\n         " + r.Error
	}
	return line
}

// printExecution shows an execution, or one step of it by name. With details a
// step comes with what it received and returned.
func printExecution(ex execution, step string, details bool) {
	fmt.Printf("Execution %s: %s (started by %s, %s, took %s)\n", ex.ID, ex.Status, ex.Mode, ago(ex.CreatedAt), ex.took())
	if ex.Error != "" {
		fmt.Printf("Error: %s\n", ex.Error)
	}
	found := false
	for _, r := range ex.NodeRuns {
		if step != "" && !strings.EqualFold(r.NodeName, step) {
			continue
		}
		found = true
		if details {
			printStep(r)
		} else {
			fmt.Println(stepLine(r))
		}
	}
	switch {
	case step != "" && !found:
		fmt.Printf("No step named %q ran in this execution.\n", step)
	case !details && found:
		fmt.Printf("\nA step whole: capiflow execution logs %s --step NAME\n", ex.ID)
	}
}

// printStep shows a step with what it logged, received and returned.
func printStep(r domain.NodeRun) {
	_, why := onlyChecked(r)
	fmt.Printf("\n== %s (%s)\n", r.NodeName, cmp.Or(why, fmt.Sprintf("%s, %s", r.Status, stepTook(r))))
	if r.Error != "" {
		fmt.Printf("Error: %s\n", r.Error)
	}
	for _, l := range r.Logs {
		fmt.Printf("log %s %s\n", l.Time.Local().Format("15:04:05"), l.Message)
	}
	fmt.Println("Input:")
	printItems(r.Input)
	for _, port := range slices.Sorted(maps.Keys(r.Output)) {
		fmt.Printf("Output (%s):\n", port)
		printItems(r.Output[port])
	}
}

// mostShown is how much of what a step received or returned is printed.
const mostShown = 4000

func printItems(items []domain.Item) {
	const indent = "  "
	b, _ := json.MarshalIndent(items, indent, "  ")
	text := string(b)
	if len(text) > mostShown {
		text = strings.ToValidUTF8(text[:mostShown], "") + "\n" + indent + "... (cut; -o json has all of it)"
	}
	fmt.Println(indent + text)
}

// printEnd says how an execution that was followed ended.
func printEnd(ex execution) {
	fmt.Fprintf(stderr, "Execution %s: %s, took %s\n", ex.ID, ex.Status, ex.took())
	if ex.Error != "" {
		fmt.Fprintf(stderr, "Error: %s\n", ex.Error)
	}
}

// printResult says how an execution ended, and shows what the last step that
// worked returned.
func printResult(ex execution) {
	printEnd(ex)
	for _, r := range slices.Backward(ex.NodeRuns) {
		if r.Status != domain.StatusSuccess {
			continue
		}
		items := []domain.Item{}
		for _, port := range slices.Sorted(maps.Keys(r.Output)) {
			items = append(items, r.Output[port]...)
		}
		fmt.Fprintf(stderr, "Result of %q:\n", r.NodeName)
		b, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(b))
		return
	}
}

// printPlan shows what a check run found: what would change, step by step, and
// the totals.
func printPlan(ex execution) {
	fmt.Fprintf(stderr, "Check of execution %s: %s. Nothing was changed.\n", ex.ID, ex.Status)
	if ex.Error != "" && !slices.ContainsFunc(ex.Plan, func(s domain.PlanStep) bool { return s.Error != "" }) {
		fmt.Fprintf(stderr, "Error: %s\n", ex.Error)
	}
	changes, unknown := 0, 0
	for _, s := range ex.Plan {
		fmt.Println(s.NodeName)
		switch s.Status {
		case "change":
			for _, ch := range s.Changes {
				line := "  ~ " + ch.Action
				if ch.Target != "" {
					line += "  " + ch.Target
				}
				if ch.Detail != "" {
					line += "  (" + ch.Detail + ")"
				}
				fmt.Println(line)
				changes++
			}
			if s.Unchanged > 0 {
				fmt.Printf("  = %d already as asked\n", s.Unchanged)
			}
		case "none":
			fmt.Println("  = already as asked")
		case "skipped":
			fmt.Println("  ? not run: it changes things and cannot say what beforehand")
			unknown++
		case "error":
			fmt.Printf("  ! %s\n", s.Error)
		}
	}
	if len(ex.Plan) == 0 {
		fmt.Println("No step of this workflow changes anything.")
	}
	fmt.Printf("\nPlan: %d to change, %d not checked.\n", changes, unknown)
}
