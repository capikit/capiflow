package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// workflow is a workflow as a list has it.
type workflow struct {
	ID                 string     `json:"id"`
	ProjectID          string     `json:"projectId"`
	FolderID           string     `json:"folderId,omitempty"`
	Name               string     `json:"name"`
	Description        string     `json:"description"`
	Active             bool       `json:"active"`
	PublishedVersionID *string    `json:"publishedVersionId"`
	NodeCount          int        `json:"nodeCount"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	LastStatus         string     `json:"lastStatus,omitempty"`
	LastRunAt          *time.Time `json:"lastRunAt,omitempty"`
	Failing            *failing   `json:"failing,omitempty"`
}

// failing says that the published version of a workflow keeps failing.
type failing struct {
	Runs        int    `json:"runs"` // failed runs in a row
	ExecutionID string `json:"executionId,omitempty"`
	Error       string `json:"error,omitempty"`
	// Check: what fails is looking for news (a feed, a mailbox), so there
	// were no runs.
	Check bool `json:"check,omitempty"`
	// NextTry is set while a schedule waits longer than usual because of it.
	NextTry *time.Time `json:"nextTry,omitempty"`
}

// count says how often it failed since it worked.
func (f failing) count() string {
	one, many := "run", "runs"
	if f.Check {
		one, many = "check for news", "checks for news"
	}
	if f.Runs == 1 {
		return "its last " + one + " failed"
	}
	return fmt.Sprintf("its last %d %s failed", f.Runs, many)
}

// state says whether its triggers are on.
func (w workflow) state() string {
	switch {
	case w.Active:
		return "active"
	case w.PublishedVersionID != nil:
		return "inactive" // it has a version to run, and is turned off
	}
	return "draft"
}

// lastRun is how and when it ran last, and how often it failed since it worked.
func (w workflow) lastRun() string {
	last := "-"
	if w.LastRunAt != nil {
		last = w.LastStatus + " " + ago(*w.LastRunAt)
	}
	switch f := w.Failing; {
	case f == nil:
	case f.Check:
		last += fmt.Sprintf(", %d failed checks for news", f.Runs)
	default:
		last += fmt.Sprintf(" (%d in a row)", f.Runs)
		if f.NextTry != nil {
			last += ", next try " + f.NextTry.Local().Format("15:04")
		}
	}
	return last
}

func workflowPath(id string) string { return "/workflows/" + url.PathEscape(id) }

// workflows lists those of the workspace, or of one project by its id.
func (c *Client) workflows(ctx context.Context, projectID string) ([]workflow, error) {
	path := "/workflows"
	if projectID != "" {
		path += "?projectId=" + url.QueryEscape(projectID)
	}
	var list []workflow
	return list, c.Do(ctx, "GET", c.ws(path), nil, &list)
}

// workflow finds one by its name, whatever its project, or by its id.
func (c *Client) workflow(ctx context.Context, ref string) (workflow, error) {
	list, err := c.workflows(ctx, "")
	if err != nil {
		return workflow{}, err
	}
	return oneWorkflow(list, ref)
}

func oneWorkflow(list []workflow, ref string) (workflow, error) {
	return named(list, ref, kindOfThing{"workflow", "workflows", "capiflow workflow"},
		func(w workflow) (string, []string) { return w.ID, []string{w.Name} })
}

// workflowNames are the names of the workspace's workflows, by their ids.
func (c *Client) workflowNames(ctx context.Context) (domain.Names, error) {
	names := domain.Names{What: "workflow"}
	list, err := c.workflows(ctx, "")
	for _, w := range list {
		names.Add(w.ID, w.Name)
	}
	return names, err
}

func workflowCmd() *cobra.Command {
	var output, projectName string
	cmd := &cobra.Command{
		Use:     "workflow",
		Aliases: []string{"workflows", "wf"},
		Short:   "Workflows: list, create, edit, publish and run them",
		Long: `Lists the workflows. A workflow is found by its name, whatever its project, or
by its id. Its steps are written in a file: capiflow workflow export NAME prints
it, capiflow apply -f FILE sends it back changed. What changes is the draft; what
its triggers run is the version published last.`,
		Example: `  capiflow workflow
  capiflow workflow --project Billing
  capiflow workflow show "Daily report"
  capiflow workflow run "Daily report"
  capiflow workflow publish "Daily report" -m "first version"
  capiflow workflow deactivate "Daily report"
  capiflow workflow export "Daily report" > daily-report.yaml`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			projectID := ""
			if projectName != "" {
				p, err := c.project(cmd.Context(), projectName)
				if err != nil {
					return err
				}
				projectID = p.ID
			}
			list, err := c.workflows(cmd.Context(), projectID)
			if err != nil {
				return err
			}
			projectOf := func(string) string { return "-" }
			if !forPrograms(output) && len(list) > 0 {
				if projectOf, err = c.projectNames(cmd.Context()); err != nil {
					return err
				}
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "PROJECT", "STATE", "STEPS", "LAST RUN", "CHANGED")
				for _, w := range list {
					t.row(w.Name, projectOf(w.ProjectID), w.state(), strconv.Itoa(w.NodeCount), w.lastRun(), ago(w.UpdatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&projectName, "project", "", "only the workflows of this project")
	cmd.AddCommand(workflowShowCmd(), workflowCreateCmd(), workflowEditCmd(), workflowMoveCmd(), workflowRunCmd(),
		workflowPublishCmd(), workflowActivateCmd(true), workflowActivateCmd(false), workflowVersionsCmd(), workflowRestoreCmd(),
		workflowResourcesCmd(), exportOf("workflow"), workflowDeleteCmd())
	return cmd
}

func workflowShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "show NAME",
		Short: "Show a workflow: its state, its last run and its steps",
		Example: `  capiflow workflow show "Daily report"
  capiflow workflow show "Daily report" -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if forPrograms(output) {
				var raw any
				if err := c.Do(cmd.Context(), "GET", c.ws(workflowPath(w.ID)), nil, &raw); err != nil {
					return err
				}
				return render(output, raw, nil)
			}
			var whole domain.Workflow
			if err := c.Do(cmd.Context(), "GET", c.ws(workflowPath(w.ID)), nil, &whole); err != nil {
				return err
			}
			p, err := c.wholeProject(cmd.Context(), w.ProjectID)
			if err != nil {
				return err
			}
			t := newTable()
			t.row("Name:", w.Name)
			t.row("Id:", w.ID)
			t.row("Project:", strings.TrimSuffix(p.Project.Name+"/"+domain.FolderPath(p.Folders, w.FolderID), "/"))
			if w.Description != "" {
				t.row("Description:", w.Description)
			}
			t.row("State:", w.state())
			t.row("Changed:", ago(w.UpdatedAt))
			t.row("Last run:", w.lastRun())
			if f := w.Failing; f != nil && f.Error != "" {
				t.row("Fails with:", f.Error)
			}
			t.flush()
			if len(whole.Graph.Nodes) == 0 {
				fmt.Printf("\nIt has no steps yet: write them in a file (capiflow explain workflow) or in the panel.\n")
				return nil
			}
			fmt.Println("\nSteps:")
			t = newTable()
			for _, n := range whole.Graph.Nodes {
				off := ""
				if n.Disabled {
					off = "(turned off)"
				}
				t.row("  "+n.Name, n.Type, off)
			}
			t.flush()
			fmt.Printf("\nAs a file: capiflow workflow export %s\n", quoted(w.Name))
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func workflowCreateCmd() *cobra.Command {
	var projectName, folderName, description string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create an empty workflow",
		Long: `Creates a workflow with no steps. Put them in the panel, ask the assistant
(capiflow assistant ask NAME "what it should do"), or write the whole workflow in a
file and create it from there: capiflow apply -f FILE.`,
		Example: `  capiflow workflow create "Daily report"
  capiflow workflow create Sync --project Billing --folder Imports`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			projectID, folderID, err := c.place(cmd.Context(), projectName, folderName)
			if err != nil {
				return err
			}
			var w workflow
			body := map[string]any{"name": args[0], "description": description, "projectId": projectID, "folderId": folderID}
			if err := c.Do(cmd.Context(), "POST", c.ws("/workflows"), body, &w); err != nil {
				return err
			}
			fmt.Printf("Created workflow %q (%s).\n", w.Name, w.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "the project to create it in (default: the first)")
	cmd.Flags().StringVar(&folderName, "folder", "", "a folder of that project (name, or path such as Reports/Daily)")
	cmd.Flags().StringVar(&description, "description", "", "what the workflow does")
	return cmd
}

// changeWorkflow sends a change of a workflow and says what was done.
func (c *Client) changeWorkflow(ctx context.Context, w workflow, change map[string]any, did string) error {
	var out workflow
	if err := c.Do(ctx, "PATCH", c.ws(workflowPath(w.ID)), change, &out); err != nil {
		return err
	}
	fmt.Printf("%s workflow %q.\n", did, cmp.Or(out.Name, w.Name))
	return nil
}

func workflowEditCmd() *cobra.Command {
	var name, description, onError string
	cmd := &cobra.Command{
		Use:   "edit NAME",
		Short: "Change a workflow's name, its description or the workflow that runs when it fails",
		Example: `  capiflow workflow edit "Daily report" --description "Sends the dollar rate at 8:00"
  capiflow workflow edit "Daily report" --error-workflow "Tell us it failed"
  capiflow workflow edit "Daily report" --error-workflow ""`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			said := cmd.Flags().Changed
			if !said("name") && !said("description") && !said("error-workflow") {
				return errors.New("nothing to change: use --name, --description or --error-workflow (its steps change in a file, capiflow workflow export NAME, or in the panel)")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			change := map[string]any{}
			if said("name") {
				change["name"] = name
			}
			if said("description") {
				change["description"] = description
			}
			if said("error-workflow") {
				change["errorWorkflowId"] = ""
				if onError != "" {
					other, err := c.workflow(cmd.Context(), onError)
					if err != nil {
						return err
					}
					change["errorWorkflowId"] = other.ID
				}
			}
			return c.changeWorkflow(cmd.Context(), w, change, "Updated")
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	cmd.Flags().StringVar(&description, "description", "", "new description")
	cmd.Flags().StringVar(&onError, "error-workflow", "", `the workflow to run when a run fails (it starts at "When a workflow fails"); "" for none`)
	return cmd
}

func workflowMoveCmd() *cobra.Command {
	var projectName, folderName string
	var root bool
	cmd := &cobra.Command{
		Use:   "move NAME (--project PROJECT | --folder FOLDER | --root)",
		Short: "Move a workflow to another project or folder",
		Example: `  capiflow workflow move "Daily report" --project Billing
  capiflow workflow move "Daily report" --folder Reports
  capiflow workflow move "Daily report" --root`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case root && folderName != "":
				return errors.New("use --folder or --root, not both")
			case !root && folderName == "" && projectName == "":
				return errors.New("say where: --project, --folder or --root")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			change, projectID := map[string]any{}, w.ProjectID
			if projectName != "" {
				p, err := c.project(cmd.Context(), projectName)
				if err != nil {
					return err
				}
				projectID, change["projectId"] = p.ID, p.ID
			}
			if root {
				change["folderId"] = ""
			}
			if folderName != "" {
				f, err := c.folder(cmd.Context(), projectID, folderName)
				if err != nil {
					return err
				}
				change["folderId"] = f.ID
			}
			return c.changeWorkflow(cmd.Context(), w, change, "Moved")
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "the project to move it to")
	cmd.Flags().StringVar(&folderName, "folder", "", "a folder of the new project, or of the one it is in")
	cmd.Flags().BoolVar(&root, "root", false, "out of any folder, to the top of the project")
	return cmd
}

func workflowPublishCmd() *cobra.Command {
	var message string
	var off bool
	cmd := &cobra.Command{
		Use:   "publish NAME",
		Short: "Publish the draft as a new version and turn its triggers on",
		Long: `Saves the draft as a new version, the one its triggers run, and turns them on:
its schedules, webhooks and the rest start. --no-activate only publishes, and
leaves the triggers as they are. A draft with something wrong in it is not
published, and the answer names the step.`,
		Example: `  capiflow workflow publish "Daily report" -m "send at 8:00"
  capiflow workflow publish "Daily report" --no-activate`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var out struct {
				Version  domain.WorkflowVersion `json:"version"`
				Workflow workflow               `json:"workflow"`
			}
			body := map[string]any{"message": message, "activate": !off}
			if err := c.Do(cmd.Context(), "POST", c.ws(workflowPath(w.ID)+"/publish"), body, &out); err != nil {
				return err
			}
			fmt.Printf("Published %q as version %d (%s).\n", w.Name, out.Version.Number, out.Workflow.state())
			return nil
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "what changed in this version")
	cmd.Flags().BoolVar(&off, "no-activate", false, "publish without turning the triggers on")
	return cmd
}

func workflowActivateCmd(on bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "activate NAME",
		Short:   "Turn a published workflow's triggers on",
		Example: `  capiflow workflow activate "Daily report"`,
	}
	is := "active"
	if !on {
		cmd = &cobra.Command{
			Use:     "deactivate NAME",
			Aliases: []string{"unpublish"},
			Short:   "Turn a workflow's triggers off (its versions stay, and it can still be run by hand)",
			Example: `  capiflow workflow deactivate "Daily report"`,
		}
		is = "inactive"
	}
	cmd.Args = cobra.ExactArgs(1)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		c, err := connect()
		if err != nil {
			return err
		}
		w, err := c.workflow(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		if err := c.Do(cmd.Context(), "POST", c.ws(workflowPath(w.ID)+"/activate"), map[string]any{"active": on}, nil); err != nil {
			return err
		}
		fmt.Printf("Workflow %q is %s.\n", w.Name, is)
		return nil
	}
	return cmd
}

func (c *Client) workflowVersions(ctx context.Context, id string) ([]domain.WorkflowVersion, error) {
	var list []domain.WorkflowVersion
	return list, c.Do(ctx, "GET", c.ws(workflowPath(id)+"/versions"), nil, &list)
}

func workflowVersionsCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "versions NAME",
		Aliases: []string{"version"},
		Short:   "List a workflow's published versions, * on the one its triggers run",
		Example: `  capiflow workflow versions "Daily report"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			list, err := c.workflowVersions(cmd.Context(), w.ID)
			if err != nil {
				return err
			}
			if len(list) == 0 && !forPrograms(output) {
				fmt.Printf("%q was not published yet: capiflow workflow publish %s\n", w.Name, quoted(w.Name))
				return nil
			}
			return render(output, list, func(t *table) {
				t.head("", "VERSION", "STEPS", "PUBLISHED", "MESSAGE")
				for _, v := range list {
					current := ""
					if w.PublishedVersionID != nil && *w.PublishedVersionID == v.ID {
						current = "*"
					}
					t.row(current, strconv.Itoa(v.Number), strconv.Itoa(len(v.Graph.Nodes)), ago(v.CreatedAt), dash(v.Message))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func workflowRestoreCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "restore NAME VERSION",
		Short: "Make the draft what a published version was (publish it for the triggers to run it)",
		Example: `  capiflow workflow versions "Daily report"
  capiflow workflow restore "Daily report" 3
  capiflow workflow publish "Daily report" -m "back to version 3"`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			list, err := c.workflowVersions(cmd.Context(), w.ID)
			if err != nil {
				return err
			}
			for _, v := range list {
				if v.ID != args[1] && strconv.Itoa(v.Number) != args[1] {
					continue
				}
				if err := c.Do(cmd.Context(), "POST", c.ws(workflowPath(w.ID)+"/versions/"+url.PathEscape(v.ID)+"/restore"), map[string]any{}, nil); err != nil {
					return err
				}
				fmt.Printf("The draft of %q is again version %d. Its triggers run it once you publish it: capiflow workflow publish %s\n", w.Name, v.Number, quoted(w.Name))
				return nil
			}
			return fmt.Errorf("%q has no version %s (capiflow workflow versions %s lists them)", w.Name, args[1], quoted(w.Name))
		},
	}
}

// usedThing is a table or an app that a workflow uses, or that its assistant
// made.
type usedThing struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	ID     string   `json:"id,omitempty"`
	Exists bool     `json:"exists"`
	State  string   `json:"state,omitempty"`
	Rows   *int64   `json:"rows,omitempty"`
	Via    []string `json:"via"`
	Steps  []string `json:"steps,omitempty"`
}

func (u usedThing) state() string {
	switch {
	case !u.Exists:
		return "MISSING"
	case u.Rows != nil:
		return plural(int(*u.Rows), "row", "rows")
	}
	return dash(u.State)
}

func workflowResourcesCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "resources NAME",
		Short: "List the tables and apps a workflow works with",
		Long: `Lists the tables its steps name, the apps whose blocks run it, and what the
assistant made in its conversation. MISSING says that a step names something that
is not there.`,
		Example: `  capiflow workflow resources "Daily report"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var used struct {
				Tables []usedThing `json:"tables"`
				Apps   []usedThing `json:"apps"`
			}
			if err := c.Do(cmd.Context(), "GET", c.ws(workflowPath(w.ID)+"/resources"), nil, &used); err != nil {
				return err
			}
			if len(used.Tables)+len(used.Apps) == 0 && !forPrograms(output) {
				fmt.Printf("%q works with no table or app.\n", w.Name)
				return nil
			}
			return render(output, used, func(t *table) {
				t.head("KIND", "NAME", "STATE", "HOW")
				for _, list := range [][]usedThing{used.Tables, used.Apps} {
					for _, u := range list {
						how := strings.Join(u.Via, ", ")
						if len(u.Steps) > 0 {
							how += ": " + strings.Join(u.Steps, ", ")
						}
						t.row(u.Kind, u.Name, u.state(), how)
					}
				}
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func workflowDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a workflow, its versions and its executions",
		Long: `Deletes a workflow for good, with its versions, its executions and its
conversation with the assistant. The tables and apps it uses stay. It asks you to
type the name first, unless --yes is given.`,
		Example: `  capiflow workflow delete "Old import"
  capiflow workflow delete "Old import" --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			w, err := c.workflow(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "the workflow", w.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(workflowPath(w.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted workflow %q.\n", w.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
