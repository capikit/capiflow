package ctl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/domain"
)

// Folders keep the workflows and tables of a project in order.

// folder finds a folder of a project by its path ("Reports/Daily"), name or id.
func (c *Client) folder(ctx context.Context, projectID, ref string) (domain.Folder, error) {
	p, err := c.wholeProject(ctx, projectID)
	if err != nil {
		return domain.Folder{}, err
	}
	f, err := domain.FindFolder(p.Folders, ref)
	if errors.Is(err, domain.ErrNotFound) {
		return f, fmt.Errorf("no folder %q in the project %s (capiflow workspace folder --project %s lists them)", ref, p.Project.Name, quoted(p.Project.Name))
	}
	return f, err
}

// place turns the names of a project and of a folder in it into ids. A folder
// without a project is one of the workspace's first project; with neither, both
// are empty.
func (c *Client) place(ctx context.Context, projectName, folderName string) (projectID, folderID string, err error) {
	if projectName == "" && folderName == "" {
		return "", "", nil
	}
	p, err := c.project(ctx, projectName)
	if err != nil || folderName == "" {
		return p.ID, "", err
	}
	f, err := c.folder(ctx, p.ID, folderName)
	return p.ID, f.ID, err
}

func folderPath(projectID string) string {
	return "/projects/" + url.PathEscape(projectID) + "/folders"
}

func folderCmd() *cobra.Command {
	var output, projectName string
	cmd := &cobra.Command{
		Use:     "folder",
		Aliases: []string{"folders"},
		Short:   "Folders of a project, for its workflows and tables; list, create, edit, move and delete them",
		Long: `Lists the folders of a project (--project; without it, the first). A folder is
found by its path (Reports/Daily), or by its name when only one has it. Move
something into one with capiflow workflow move NAME --folder FOLDER, or capiflow
table move NAME --folder FOLDER.`,
		Example: `  capiflow workspace folder --project Billing
  capiflow workspace folder create Reports --project Billing
  capiflow workspace folder create Daily --parent Reports
  capiflow workspace folder edit Reports/Daily --name "Every day"
  capiflow workspace folder move "Reports/Every day" --root
  capiflow workspace folder delete "Every day"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.project(cmd.Context(), projectName)
			if err != nil {
				return err
			}
			whole, err := c.wholeProject(cmd.Context(), p.ID)
			if err != nil {
				return err
			}
			var tables []tableInfo
			if err := c.Do(cmd.Context(), "GET", c.ws("/tables"+projectQuery(p.ID)), nil, &tables); err != nil {
				return err
			}
			folders, workflowsIn, tablesIn := whole.Folders, map[string]int{}, map[string]int{}
			sort.Slice(folders, func(i, j int) bool {
				return domain.FolderPath(folders, folders[i].ID) < domain.FolderPath(folders, folders[j].ID)
			})
			for _, w := range whole.Workflows {
				workflowsIn[w.FolderID]++
			}
			for _, t := range tables {
				tablesIn[t.FolderID]++
			}
			if len(folders) == 0 && !forPrograms(output) {
				fmt.Printf("The project %s has no folder. Create one with: capiflow workspace folder create NAME --project %s\n", p.Name, quoted(p.Name))
				return nil
			}
			return render(output, folders, func(t *table) {
				t.head("FOLDER", "WORKFLOWS", "TABLES", "ID")
				for _, f := range folders {
					t.row(domain.FolderPath(folders, f.ID), fmt.Sprint(workflowsIn[f.ID]), fmt.Sprint(tablesIn[f.ID]), f.ID)
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.PersistentFlags().StringVar(&projectName, "project", "", "the project it is in (default: the first)")
	cmd.AddCommand(folderCreateCmd(&projectName), folderEditCmd(&projectName), folderMoveCmd(&projectName), folderDeleteCmd(&projectName))
	return cmd
}

func folderCreateCmd(projectName *string) *cobra.Command {
	var parent string
	cmd := &cobra.Command{
		Use:     "create NAME",
		Short:   "Create a folder",
		Example: `  capiflow workspace folder create Daily --parent Reports --project Billing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.project(cmd.Context(), *projectName)
			if err != nil {
				return err
			}
			body := map[string]any{"name": args[0]}
			if parent != "" {
				f, err := c.folder(cmd.Context(), p.ID, parent)
				if err != nil {
					return err
				}
				body["parentId"] = f.ID
			}
			var f domain.Folder
			if err := c.Do(cmd.Context(), "POST", c.ws(folderPath(p.ID)), body, &f); err != nil {
				return err
			}
			fmt.Printf("Created folder %q in the project %s.\n", f.Name, p.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&parent, "parent", "", "the folder to create it in")
	return cmd
}

// changeFolder sends a change of a folder. body gives it once the project and
// the folder are known.
func changeFolder(cmd *cobra.Command, projectName, ref, did string, body func(c *Client, projectID string) (map[string]any, error)) error {
	c, err := connect()
	if err != nil {
		return err
	}
	p, err := c.project(cmd.Context(), projectName)
	if err != nil {
		return err
	}
	f, err := c.folder(cmd.Context(), p.ID, ref)
	if err != nil {
		return err
	}
	change, err := body(c, p.ID)
	if err != nil {
		return err
	}
	var out domain.Folder
	if err := c.Do(cmd.Context(), "PATCH", c.ws(folderPath(p.ID)+"/"+url.PathEscape(f.ID)), change, &out); err != nil {
		return err
	}
	fmt.Printf("%s folder %q.\n", did, out.Name)
	return nil
}

func folderEditCmd(projectName *string) *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use:     "edit FOLDER",
		Short:   "Change a folder's name",
		Example: `  capiflow workspace folder edit Reports --name Monthly --project Billing`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if name == "" {
				return errors.New("nothing to change: use --name")
			}
			return changeFolder(cmd, *projectName, args[0], "Updated", func(*Client, string) (map[string]any, error) {
				return map[string]any{"name": name}, nil
			})
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new name")
	return cmd
}

func folderMoveCmd(projectName *string) *cobra.Command {
	var parent string
	var root bool
	cmd := &cobra.Command{
		Use:   "move FOLDER (--parent FOLDER | --root)",
		Short: "Move a folder, with what is in it, into another folder or to the top of the project",
		Example: `  capiflow workspace folder move Daily --parent Archive
  capiflow workspace folder move Archive/Daily --root`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if root == (parent != "") {
				return errors.New("say where: --parent FOLDER, or --root")
			}
			return changeFolder(cmd, *projectName, args[0], "Moved", func(c *Client, projectID string) (map[string]any, error) {
				if root {
					return map[string]any{"parentId": ""}, nil
				}
				f, err := c.folder(cmd.Context(), projectID, parent)
				return map[string]any{"parentId": f.ID}, err
			})
		},
	}
	cmd.Flags().StringVar(&parent, "parent", "", "the folder to move it into")
	cmd.Flags().BoolVar(&root, "root", false, "to the top of the project")
	return cmd
}

func folderDeleteCmd(projectName *string) *cobra.Command {
	return &cobra.Command{
		Use:     "delete FOLDER",
		Short:   "Delete an empty folder",
		Example: `  capiflow workspace folder delete Reports/Old`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			p, err := c.project(cmd.Context(), *projectName)
			if err != nil {
				return err
			}
			f, err := c.folder(cmd.Context(), p.ID, args[0])
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws(folderPath(p.ID)+"/"+url.PathEscape(f.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted folder %q.\n", f.Name)
			return nil
		},
	}
}
