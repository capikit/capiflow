package ctl

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"
)

// How answers are written: tables for people, JSON and YAML for programs.

// outputFlag adds -o to a command that prints a table.
func outputFlag(cmd *cobra.Command, output *string) {
	cmd.Flags().StringVarP(output, "output", "o", "table", "table, json or yaml")
}

// forPrograms reports whether an answer is asked for as a program reads it, or
// in a form that render refuses.
func forPrograms(output string) bool { return output != "" && output != "table" }

type table struct {
	w      *tabwriter.Writer
	headed bool // it is a list, with the names of its columns
	rows   int
}

func newTable() *table { return &table{w: tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)} }

func (t *table) head(cols ...string) {
	t.row(cols...)
	t.headed, t.rows = true, 0
}

func (t *table) row(cols ...string) {
	t.rows++
	fmt.Fprintln(t.w, strings.Join(cols, "\t"))
}

func (t *table) flush() { t.w.Flush() }

// render writes v as JSON or YAML, or as a table built by fill.
func render(format string, v any, fill func(*table)) error {
	switch format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	case "yaml":
		// Through JSON, so field names match the API.
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(b, &generic); err != nil {
			return err
		}
		out, err := yaml.Marshal(generic)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(out)
		return err
	case "table", "":
		if fill == nil {
			return render("yaml", v, nil)
		}
		t := newTable()
		fill(t)
		t.flush()
		if t.headed && t.rows == 0 && connected != nil {
			connected.explainEmpty()
		}
		return nil
	}
	return fmt.Errorf("unknown output %q: use table, json or yaml", format)
}

// ago is how long since t, for people: "5m ago", and the day once it is old.
func ago(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return t.Local().Format("2006-01-02")
}

func agoPtr(t *time.Time) string {
	if t == nil {
		return "-"
	}
	return ago(*t)
}

// lasted is a time as people read it: 340ms, 2.1s, 3m20s.
func lasted(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return d.Round(100 * time.Millisecond).String()
}

// sizeText is a number of bytes as people read it: 12 B, 1.4 MB, 2 GB (each
// 1024 of the one before, as the server and the panel count them).
func sizeText(n int64) string {
	size, unit := float64(n), "B"
	for _, larger := range []string{"KB", "MB", "GB", "TB"} {
		if size < 1024 {
			break
		}
		size, unit = size/1024, larger
	}
	return strings.TrimSuffix(strconv.FormatFloat(size, 'f', 1, 64), ".0") + " " + unit
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
