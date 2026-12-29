package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/manifest"
)

// tableInfo is a table as the server lists it.
type tableInfo struct {
	Name      string                 `json:"name"`
	Columns   []manifest.TableColumn `json:"columns"`
	Rows      int64                  `json:"rows"`
	ProjectID string                 `json:"projectId"`
	FolderID  string                 `json:"folderId"`
	UpdatedAt time.Time              `json:"updatedAt"`
}

func tablePath(name string) string { return "/tables/" + url.PathEscape(name) }

func (c *Client) table(ctx context.Context, name string) (tableInfo, error) {
	var t tableInfo
	return t, c.Do(ctx, "GET", c.ws(tablePath(name)), nil, &t)
}

// places gives the names of the project and of the folder a table is in, "" for
// none.
func (c *Client) places(ctx context.Context, list []tableInfo) (func(tableInfo) (project, folder string), error) {
	projectOf, err := c.projectNames(ctx)
	if err != nil {
		return nil, err
	}
	folders := map[string][]domain.Folder{} // by project, each read once
	for _, t := range list {
		if _, read := folders[t.ProjectID]; t.FolderID == "" || read {
			continue
		}
		p, err := c.wholeProject(ctx, t.ProjectID)
		if err != nil {
			return nil, err
		}
		folders[t.ProjectID] = p.Folders
	}
	return func(t tableInfo) (string, string) {
		return strings.TrimPrefix(projectOf(t.ProjectID), "-"), domain.FolderPath(folders[t.ProjectID], t.FolderID)
	}, nil
}

// tablePlace is place for a table, which may be in no project: a folder does
// not say which project it is of.
func (c *Client) tablePlace(ctx context.Context, projectName, folderName string) (projectID, folderID string, err error) {
	if projectName == "" && folderName != "" {
		return "", "", errors.New("a folder needs its project: add --project")
	}
	return c.place(ctx, projectName, folderName)
}

// columns reads columns written as NAME or NAME:TYPE; a text without a type.
func columns(written []string) []manifest.TableColumn {
	list := []manifest.TableColumn{}
	for _, w := range written {
		name, kind, ok := strings.Cut(w, ":")
		if !ok {
			kind = "text"
		}
		list = append(list, manifest.TableColumn{Name: name, Type: kind})
	}
	return list
}

func tableCmd() *cobra.Command {
	var output, projectName string
	cmd := &cobra.Command{
		Use:     "table",
		Aliases: []string{"tables"},
		Short:   "Tables: list, create and change them, their rows, and CSV files in and out",
		Long: `Lists the tables. A table keeps rows of the workspace's own data; workflows write
and read them, apps show them. Its name is unique in the workspace, whatever the
project and folder it is in, so what uses it finds it after a move.

Create one here, or from a file that describes it: capiflow apply -f FILE (see
capiflow explain table).`,
		Example: `  capiflow table
  capiflow table --project Finance
  capiflow table --project none                  # those in no project
  capiflow table create quotes --column coin:text --column price:number --project Finance
  capiflow table row list quotes --where '[{"column":"coin","op":"eq","value":"USD"}]' --sort -id
  capiflow table row create quotes --set coin=USD --set price=5.42
  capiflow table import quotes quotes.csv --create
  capiflow table export quotes -o quotes.csv
  capiflow table edit quotes --rename price=bid --drop note`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			var list []tableInfo
			if err := c.Do(cmd.Context(), "GET", c.ws("/tables"+projectQuery(projectName)), nil, &list); err != nil {
				return err
			}
			at := func(tableInfo) (string, string) { return "", "" }
			if !forPrograms(output) && len(list) > 0 {
				if at, err = c.places(cmd.Context(), list); err != nil {
					return err
				}
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "PROJECT", "FOLDER", "ROWS", "COLUMNS", "CHANGED")
				for _, x := range list {
					p, f := at(x)
					t.row(x.Name, dash(p), dash(f), fmt.Sprint(x.Rows), strconv.Itoa(len(x.Columns)), ago(x.UpdatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	projectFlag(cmd, &projectName, "tables")
	cmd.AddCommand(tableShowCmd(), tableCreateCmd(), tableEditCmd(), tableMoveCmd(), rowCmd(), tableImportCmd(), tableExportCmd(), tableUsesCmd(), tableDeleteCmd())
	return cmd
}

func tableShowCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "show NAME",
		Short: "Show a table: where it is, how many rows it has and its columns",
		Example: `  capiflow table show quotes
  capiflow table show quotes -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			x, err := c.table(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, x, nil)
			}
			at, err := c.places(cmd.Context(), []tableInfo{x})
			if err != nil {
				return err
			}
			p, f := at(x)
			fmt.Printf("Table:   %s (%s)\n", x.Name, plural(int(x.Rows), "row", "rows"))
			fmt.Printf("Project: %s\n", dash(strings.TrimSuffix(p+"/"+f, "/")))
			fmt.Printf("Changed: %s\n\n", ago(x.UpdatedAt))
			t := newTable()
			t.head("COLUMN", "TYPE")
			for _, col := range x.Columns {
				t.row(col.Name, col.Type)
			}
			t.flush()
			return nil
		},
	}
	outputFlag(cmd, &output)
	return cmd
}

func tableCreateCmd() *cobra.Command {
	var cols []string
	var projectName, folderName string
	cmd := &cobra.Command{
		Use:   "create NAME",
		Short: "Create a table",
		Long: `Creates a table. Each --column is NAME or NAME:TYPE; the types are text (the usual
one), number, boolean, date and json. The table's name is unique in the workspace.`,
		Example: `  capiflow table create quotes --column coin --column price:number
  capiflow table create invoices --column total:number --project Finance --folder Reports`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			projectID, folderID, err := c.tablePlace(cmd.Context(), projectName, folderName)
			if err != nil {
				return err
			}
			body := map[string]any{"name": args[0], "columns": columns(cols), "projectId": projectID, "folderId": folderID}
			if err := c.Do(cmd.Context(), "POST", c.ws("/tables"), body, nil); err != nil {
				return err
			}
			fmt.Printf("Created table %q.\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&cols, "column", nil, "NAME or NAME:TYPE of a column (repeat)")
	cmd.Flags().StringVar(&projectName, "project", "", "the project to put it in (default: none)")
	cmd.Flags().StringVar(&folderName, "folder", "", "a folder of that project (name, or path such as Reports/Daily)")
	return cmd
}

func tableEditCmd() *cobra.Command {
	var add, drop, rename []string
	cmd := &cobra.Command{
		Use:   "edit NAME",
		Short: "Add, rename or drop columns",
		Long: `Changes the columns of a table. A new one is NAME or NAME:TYPE (text, number,
boolean, date or json). Dropping a column deletes what the rows hold in it. Nothing
else is adjusted: capiflow table uses NAME --column COLUMN says what names it.`,
		Example: `  capiflow table edit quotes --add source --add seen:date
  capiflow table edit quotes --rename price=bid --drop note`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			change := map[string]any{}
			if len(add) > 0 {
				change["add"] = columns(add)
			}
			if len(drop) > 0 {
				change["drop"] = drop
			}
			if len(rename) > 0 {
				names, err := keyValues(rename, true)
				if err != nil {
					return err
				}
				change["rename"] = names
			}
			if len(change) == 0 {
				return errors.New("nothing to change: use --add, --rename or --drop")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws(tablePath(args[0])), change, nil); err != nil {
				return err
			}
			fmt.Printf("Updated table %q.\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&add, "add", nil, "NAME or NAME:TYPE of a column to add (repeat)")
	cmd.Flags().StringArrayVar(&rename, "rename", nil, "OLD=NEW name of a column (repeat)")
	cmd.Flags().StringArrayVar(&drop, "drop", nil, "a column to drop (repeat)")
	return cmd
}

func tableMoveCmd() *cobra.Command {
	var projectName, folderName string
	var none, root bool
	cmd := &cobra.Command{
		Use:   "move NAME (--project PROJECT | --folder FOLDER | --root | --no-project)",
		Short: "Move a table to another project or folder, or out of any project",
		Long: `Moves a table. Its name, columns and rows stay as they are, so the steps and apps
that use it go on working.`,
		Example: `  capiflow table move quotes --project Finance
  capiflow table move quotes --project Finance --folder Reports/Daily
  capiflow table move quotes --root          # out of its folder, to the top of its project
  capiflow table move quotes --no-project`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case none && (projectName != "" || folderName != "" || root):
				return errors.New("--no-project goes alone")
			case root && folderName != "":
				return errors.New("use --folder or --root, not both")
			case !none && !root && projectName == "" && folderName == "":
				return errors.New("say where: --project, --folder, --root or --no-project")
			}
			c, err := connect()
			if err != nil {
				return err
			}
			change := map[string]any{"projectId": "", "folderId": ""}
			if !none {
				if change, err = c.tableMove(cmd.Context(), args[0], projectName, folderName); err != nil {
					return err
				}
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws(tablePath(args[0])), change, nil); err != nil {
				return err
			}
			fmt.Printf("Moved table %q.\n", args[0])
			return nil
		},
	}
	cmd.Flags().StringVar(&projectName, "project", "", "the project to move it to")
	cmd.Flags().StringVar(&folderName, "folder", "", "a folder of the new project, or of the one it is in")
	cmd.Flags().BoolVar(&root, "root", false, "out of any folder, to the top of the project")
	cmd.Flags().BoolVar(&none, "no-project", false, "out of any project")
	return cmd
}

// tableMove is the change that puts a table in a project and a folder of it. No
// project keeps the one it is in, no folder is the top of the project.
func (c *Client) tableMove(ctx context.Context, name, projectName, folderName string) (map[string]any, error) {
	x, err := c.table(ctx, name)
	if err != nil {
		return nil, err
	}
	projectID := x.ProjectID
	if projectName != "" {
		p, err := c.project(ctx, projectName)
		if err != nil {
			return nil, err
		}
		projectID = p.ID
	}
	if projectID == "" {
		return nil, fmt.Errorf("the table %q is in no project: add --project", name)
	}
	change := map[string]any{"projectId": projectID, "folderId": ""}
	if folderName != "" {
		f, err := c.folder(ctx, projectID, folderName)
		if err != nil {
			return nil, err
		}
		change["folderId"] = f.ID
	}
	return change, nil
}

func tableDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a table and all its rows",
		Long: `Deletes a table and its rows for good. What uses it is not adjusted: capiflow table
uses NAME says which workflows and apps name it.`,
		Example: `  capiflow table delete old_quotes --yes`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			x, err := c.table(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if x.Rows > 0 {
				fmt.Fprintf(stderr, "The table %s has %s.\n", x.Name, plural(int(x.Rows), "row", "rows"))
			}
			if err := confirmDelete(yes, "the table", x.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(tablePath(x.Name)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted table %q.\n", x.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}

// tableUsesCmd answers what to look at before a table or a column goes.
func tableUsesCmd() *cobra.Command {
	var output, column string
	cmd := &cobra.Command{
		Use:   "uses NAME",
		Short: "List the workflows and apps that name a table, or one of its columns",
		Long: `Lists the workflows, with their steps, and the apps that name a table. Nothing
adjusts them when the table is deleted, or when a column is renamed or dropped: look
here first. --column keeps those that also mention that column.`,
		Example: `  capiflow table uses customers
  capiflow table uses customers --column email`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			path := tablePath(args[0]) + "/uses"
			if column != "" {
				path += "?column=" + url.QueryEscape(column)
			}
			type use struct {
				ID    string   `json:"id"`
				Name  string   `json:"name"`
				Steps []string `json:"steps,omitempty"`
			}
			var uses struct {
				Workflows []use `json:"workflows"`
				Apps      []use `json:"apps"`
			}
			if err := c.Do(cmd.Context(), "GET", c.ws(path), nil, &uses); err != nil {
				return err
			}
			if len(uses.Workflows)+len(uses.Apps) == 0 && !forPrograms(output) {
				fmt.Println("No workflow or app names it.")
				return nil
			}
			return render(output, uses, func(t *table) {
				t.head("KIND", "NAME", "STEPS")
				for _, w := range uses.Workflows {
					t.row("workflow", w.Name, strings.Join(w.Steps, ", "))
				}
				for _, a := range uses.Apps {
					t.row("app", a.Name, "-")
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&column, "column", "", "only what also mentions this column")
	return cmd
}

func tableImportCmd() *cobra.Command {
	var create bool
	var projectName, folderName string
	var cols []string
	cmd := &cobra.Command{
		Use:   "import NAME FILE.csv",
		Short: "Add the rows of a CSV file (its first line names the columns)",
		Long: `Adds each line of a CSV file as a row. The first line names the columns. With
--create a missing table is made. "-" reads standard input. Up to 20 MB.

The values may be kept apart by commas, semicolons or tabs. A column the table lacks
is added, with the type all its values have: number (1234.50, 1.234,50, R$ 10,00),
date (2026-03-01, 01/03/2026 14:30), boolean (yes, no, sim, não, true), or text. Codes
stay text (007, a phone number); --column says another type. A time without a time
zone is read on this machine's clock. When a line does not fit, nothing is imported
and the message names the line.`,
		Example: `  capiflow table import quotes quotes.csv --create
  capiflow table import customers customers.csv --create --project Sales --column code:text
  cat export.csv | capiflow table import quotes -`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, col := range cols {
				if !strings.Contains(col, ":") {
					return fmt.Errorf("--column takes NAME:TYPE, not %q", col)
				}
			}
			var in io.Reader = os.Stdin
			if args[1] != "-" {
				f, err := os.Open(args[1])
				if err != nil {
					return err
				}
				defer f.Close()
				in = f
			}
			c, err := connect()
			if err != nil {
				return err
			}
			projectID, folderID, err := c.tablePlace(cmd.Context(), projectName, folderName)
			if err != nil {
				return err
			}
			q := url.Values{"type": cols}
			for k, v := range map[string]string{"projectId": projectID, "folderId": folderID, "tz": localZone()} {
				if v != "" {
					q.Set(k, v)
				}
			}
			if create {
				q.Set("create", "1")
			}
			resp, err := c.Stream(cmd.Context(), "POST", c.ws(tablePath(args[0])+"/import")+"?"+q.Encode(), in, "text/csv")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			var out struct {
				Imported int                    `json:"imported"`
				Columns  []manifest.TableColumn `json:"columns"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
				return fmt.Errorf("unexpected answer from the server: %w", err)
			}
			fmt.Printf("Imported %s into %q.\n", plural(out.Imported, "row", "rows"), args[0])
			if len(out.Columns) > 0 {
				said := make([]string, len(out.Columns))
				for i, col := range out.Columns {
					said[i] = fmt.Sprintf("%s (%s)", col.Name, col.Type)
				}
				fmt.Println("New columns: " + strings.Join(said, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&create, "create", false, "create the table when it is not there")
	cmd.Flags().StringVar(&projectName, "project", "", "the project to create it in (default: none)")
	cmd.Flags().StringVar(&folderName, "folder", "", "a folder of that project (name, or path such as Reports/Daily)")
	cmd.Flags().StringArrayVar(&cols, "column", nil, "NAME:TYPE of a new column whose values would tell another type (repeat)")
	return cmd
}

func tableExportCmd() *cobra.Command {
	var out, separator, tz string
	var bom bool
	cmd := &cobra.Command{
		Use:   "export NAME",
		Short: "Write every row as CSV (up to 100 000)",
		Long: `Writes the rows of a table as CSV, the way a script reads them: commas, and dates as
2026-03-01T14:30:00Z. For a spreadsheet program: --separator semicolon where the comma
marks decimals (Portuguese, Spanish), --bom so that it reads the accents, and --tz for
dates on the clock of a place.

The table without its rows, as a file for capiflow apply: capiflow export table NAME.`,
		Example: `  capiflow table export quotes -o quotes.csv
  capiflow table export quotes --separator semicolon --bom --tz America/Sao_Paulo -o quotes.csv`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			q := url.Values{}
			if separator != "comma" {
				q.Set("separator", separator)
			}
			if bom {
				q.Set("bom", "1")
			}
			if tz != "" {
				q.Set("tz", tz)
			}
			resp, err := c.Stream(cmd.Context(), "GET", c.ws(tablePath(args[0])+"/export.csv?"+q.Encode()), nil, "")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			return writeOut(out, resp.Body)
		},
	}
	outFlag(cmd, &out)
	cmd.Flags().StringVar(&separator, "separator", "comma", "what keeps the values apart: comma, semicolon (decimals then have a comma) or tab")
	cmd.Flags().BoolVar(&bom, "bom", false, "write the byte-order mark, by which spreadsheet programs know the text is UTF-8")
	cmd.Flags().StringVar(&tz, "tz", "", "write dates on this clock (America/Sao_Paulo)")
	return cmd
}

// outFlag adds the -o of a command that writes a file.
func outFlag(cmd *cobra.Command, out *string) {
	cmd.Flags().StringVarP(out, "output", "o", "", "file to write (default: standard output)")
}

// writeOut writes to a file, or to standard output when none is named.
func writeOut(file string, r io.Reader) error {
	if file == "" || file == "-" {
		_, err := io.Copy(os.Stdout, r)
		return err
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	fmt.Fprintf(stderr, "Wrote %s\n", file)
	return nil
}
