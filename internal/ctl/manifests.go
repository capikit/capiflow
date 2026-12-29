package ctl

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

func manifestCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "manifest",
		Aliases: []string{"manifests"},
		Short:   "The server's manifests folder: YAML files it applies when they change",
		Long: `Shows the manifests folder (manifests.dir, data_dir/manifests by default) and
what each file did. The server reads it every few seconds and applies the new
and changed files as capiflow apply --publish does: tables, workflows and apps,
several in a file separated by ---.

Files directly in the folder go to the oldest workspace; files in a folder
inside it go to the workspace with that name (or id). They act as the
workspace's owner. Deleting a file deletes nothing: delete what it describes itself.`,
		Example: `  capiflow admin manifest
  sudo cp report.yaml /opt/capiflow/data/manifests/Marketing/`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var out struct {
				Enabled bool   `json:"enabled"`
				Dir     string `json:"dir"`
				Files   []struct {
					Path      string    `json:"path"`
					Workspace string    `json:"workspace"`
					Status    string    `json:"status"`
					Messages  []string  `json:"messages"`
					Error     string    `json:"error"`
					AppliedAt time.Time `json:"appliedAt"`
				} `json:"files"`
			}
			if err := c.Do(cmd.Context(), "GET", "/manifests", nil, &out); err != nil {
				return err
			}
			return render(output, out, func(t *table) {
				if !out.Enabled {
					fmt.Println("The manifests folder is turned off (manifests.dir: off).")
					return
				}
				t.head("FILE", "WORKSPACE", "STATUS", "WHEN", "RESULT")
				for _, f := range out.Files {
					res := strings.Join(f.Messages, "; ")
					if f.Error != "" {
						res = f.Error
					}
					t.row(f.Path, f.Workspace, f.Status, f.AppliedAt.Local().Format("2006-01-02 15:04:05"), res)
				}
				t.flush()
				fmt.Printf("\nFolder: %s\n", out.Dir)
			})
		},
	}
	outputFlag(cmd, &output)
	return cmd
}
