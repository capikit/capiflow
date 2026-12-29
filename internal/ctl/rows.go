package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

func rowCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "row",
		Aliases: []string{"rows"},
		Short:   "Rows of a table: list, create, edit and delete them",
		Long: `Values given with --set COLUMN=VALUE are read as JSON when they are valid JSON
(numbers, true or false, null, objects, lists, "quoted text"); anything else is a
text. Quote digits to keep them a text: --set code='"007"'.`,
		Example: `  capiflow table row list quotes --limit 10 --sort -id
  capiflow table row create quotes --set coin=USD --set price=5.42
  capiflow table row create quotes -f rows.json
  capiflow table row edit quotes 12 --set price=5.5
  capiflow table row delete quotes 12 13`,
	}
	cmd.AddCommand(rowListCmd(), rowCreateCmd(), rowEditCmd(), rowDeleteCmd())
	return cmd
}

func rowListCmd() *cobra.Command {
	var output, where, search, sortBy string
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "list TABLE",
		Short: "List rows: find with --search, filter with --where, order with --sort",
		Example: `  capiflow table row list quotes --sort -id --limit 5
  capiflow table row list customers --search "ana sao paulo"
  capiflow table row list quotes --where '[{"column":"price","op":"gt","value":5}]' -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			q := url.Values{"limit": {strconv.Itoa(limit)}}
			if offset > 0 {
				q.Set("offset", strconv.Itoa(offset))
			}
			for k, v := range map[string]string{"sort": sortBy, "where": where, "search": search} {
				if v != "" {
					q.Set(k, v)
				}
			}
			var page struct {
				Rows  []map[string]any `json:"rows"`
				Total int64            `json:"total"`
			}
			if err := c.Do(cmd.Context(), "GET", c.ws(tablePath(args[0])+"/rows?"+q.Encode()), nil, &page); err != nil {
				return err
			}
			if forPrograms(output) {
				return render(output, page.Rows, nil)
			}
			x, err := c.table(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			t := newTable()
			head := []string{"ID"}
			for _, col := range x.Columns {
				head = append(head, strings.ToUpper(col.Name))
			}
			t.head(head...)
			for _, r := range page.Rows {
				row := []string{cell(r["id"])}
				for _, col := range x.Columns {
					row = append(row, cell(r[col.Name]))
				}
				t.row(row...)
			}
			t.flush()
			if n := len(page.Rows); int64(n) < page.Total {
				fmt.Fprintf(stderr, "%d of %d rows (see --limit and --offset)\n", n, page.Total)
			}
			return nil
		},
	}
	outputFlag(cmd, &output)
	cmd.Flags().StringVar(&where, "where", "", `filters as JSON: [{"column":"c","op":"eq|ne|gt|gte|lt|lte|contains|in","value":...}]`)
	cmd.Flags().StringVar(&search, "search", "", "words to find, each in some column, whatever the accents and the capitals")
	cmd.Flags().StringVar(&sortBy, "sort", "", "columns to order by, with commas; -COLUMN is from the last to the first")
	cmd.Flags().IntVar(&limit, "limit", 100, "most rows")
	cmd.Flags().IntVar(&offset, "offset", 0, "rows to skip")
	return cmd
}

// cell is a value of a row, on one line.
func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return "-"
	case string:
		return strings.Join(strings.Fields(x), " ")
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any, []any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return fmt.Sprint(v)
}

// rowValues are the flags that say what a row holds.
type rowValues struct {
	sets       []string
	data, file string
}

func (v *rowValues) flags(cmd *cobra.Command, what string) {
	cmd.Flags().StringArrayVar(&v.sets, "set", nil, "COLUMN=VALUE (repeat)")
	cmd.Flags().StringVar(&v.data, "data", "", what+", as JSON or YAML")
	cmd.Flags().StringVarP(&v.file, "file", "f", "", "a file with "+what+", as JSON or YAML (- for standard input)")
}

func (v *rowValues) read() (any, error) {
	body, err := readDoc(v.data, v.file)
	switch {
	case err != nil:
		return nil, err
	case len(v.sets) > 0 && body != nil:
		return nil, errors.New("use --set or --data/--file, not both")
	case len(v.sets) > 0:
		return keyValues(v.sets, false)
	case body == nil:
		return nil, errors.New("say what it holds: --set COLUMN=VALUE, --data or -f FILE")
	}
	return body, nil
}

func rowCreateCmd() *cobra.Command {
	var values rowValues
	cmd := &cobra.Command{
		Use:   "create TABLE",
		Short: "Add a row, or several from a list",
		Example: `  capiflow table row create quotes --set coin=USD --set price=5.42
  echo '[{"coin":"EUR","price":6.1},{"coin":"GBP","price":7}]' | capiflow table row create quotes -f -`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := values.read()
			if err != nil {
				return err
			}
			c, err := connect()
			if err != nil {
				return err
			}
			var rows []map[string]any
			if err := c.Do(cmd.Context(), "POST", c.ws(tablePath(args[0])+"/rows"), body, &rows); err != nil {
				return err
			}
			ids := make([]string, len(rows))
			for i, r := range rows {
				ids[i] = cell(r["id"])
			}
			fmt.Printf("Created %s in %q: id %s\n", plural(len(rows), "row", "rows"), args[0], strings.Join(ids, ", "))
			return nil
		},
	}
	values.flags(cmd, "a row (an object) or rows (a list of them)")
	return cmd
}

func rowEditCmd() *cobra.Command {
	var values rowValues
	cmd := &cobra.Command{
		Use:     "edit TABLE ID",
		Short:   "Change what a row holds",
		Example: `  capiflow table row edit quotes 12 --set price=5.5 --set note=null`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := values.read()
			if err != nil {
				return err
			}
			c, err := connect()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "PATCH", c.ws(tablePath(args[0])+"/rows/"+url.PathEscape(args[1])), body, nil); err != nil {
				return err
			}
			fmt.Printf("Updated row %s of %q.\n", args[1], args[0])
			return nil
		},
	}
	values.flags(cmd, "the changes, an object")
	return cmd
}

func rowDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete TABLE ID...",
		Short:   "Delete rows by their ids",
		Example: `  capiflow table row delete quotes 12 13`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			for _, id := range args[1:] {
				if err := c.Do(cmd.Context(), "DELETE", c.ws(tablePath(args[0])+"/rows/"+url.PathEscape(id)), nil, nil); err != nil {
					return fmt.Errorf("row %s: %w", id, err)
				}
			}
			fmt.Printf("Deleted %s from %q.\n", plural(len(args)-1, "row", "rows"), args[0])
			return nil
		},
	}
}
