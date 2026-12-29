package ctl

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
)

// backupInfo mirrors backup.Info.
type backupInfo struct {
	Name     string    `json:"name"`
	Size     int64     `json:"size"`
	Created  time.Time `json:"created"`
	Manifest *struct {
		Trigger    string   `json:"trigger"`
		Database   string   `json:"database"`
		Workspaces []string `json:"workspaces"`
	} `json:"manifest"`
}

func backupCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "backup",
		Aliases: []string{"backups"},
		Short:   "Backups of the whole server: make, download, delete, and when they are made",
		Long: `Lists the server's backups. Each is one .tar.gz with its database (SQLite), the
tables of every workspace, the certificates and the installed modules. They are
made on a schedule (03:00 every day on a new server) and old ones are deleted by
count and by age: capiflow admin backup settings changes both.

Restoring needs the server stopped: download a backup, stop capiflow and run
capiflow local restore FILE on the server (see capiflow local restore --help).`,
		Example: `  capiflow admin backup
  capiflow admin backup create
  capiflow admin backup download capiflow-20261214-030000.tar.gz`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var out struct {
				Backups  []backupInfo `json:"backups"`
				Dir      string       `json:"dir"`
				Schedule string       `json:"schedule"`
				Next     *time.Time   `json:"next"`
				Keep     int          `json:"keep"`
				KeepDays int          `json:"keepDays"`
				Database string       `json:"database"`
				Disks    []struct {
					Path string `json:"path"`
					Used int64  `json:"used"`
					Free int64  `json:"free"`
				} `json:"disks"`
			}
			if err := c.Do(cmd.Context(), "GET", "/backups", nil, &out); err != nil {
				return err
			}
			return render(output, out, func(t *table) {
				t.head("NAME", "SIZE", "MADE", "BY")
				for _, b := range out.Backups {
					by := ""
					if b.Manifest != nil {
						by = b.Manifest.Trigger
					}
					t.row(b.Name, sizeText(b.Size), b.Created.Local().Format("2006-01-02 15:04"), by)
				}
				t.flush()
				sched := "off"
				if out.Schedule != "" {
					sched = out.Schedule
					if out.Next != nil {
						sched += " (next " + out.Next.Local().Format("2006-01-02 15:04") + ")"
					}
				}
				fmt.Printf("\nKept in %s; schedule %s; %s.\n", out.Dir, sched, retentionText(out.Keep, out.KeepDays))
				for _, d := range out.Disks {
					fmt.Printf("Disk of %s: %s free of %s.\n", d.Path, sizeText(d.Free), sizeText(d.Used+d.Free))
				}
				if out.Database == "external" {
					fmt.Println("The database is Postgres or MySQL: back it up with its own tools (pg_dump, mysqldump).")
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(backupCreateCmd(), backupDownloadCmd(), backupDeleteCmd(), backupSettingsCmd())
	return cmd
}

func backupCreateCmd() *cobra.Command {
	var noWait bool
	cmd := &cobra.Command{
		Use:     "create",
		Short:   "Make a backup now (waits until it is done)",
		Example: `  capiflow admin backup create`,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "POST", "/backups", nil, nil); err != nil {
				return err
			}
			if noWait {
				fmt.Println("Backup started.")
				return nil
			}
			fmt.Fprint(stderr, "Making the backup")
			for {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(2 * waitEvery):
				}
				var st struct {
					Backups   []backupInfo `json:"backups"`
					Running   bool         `json:"running"`
					LastError string       `json:"lastError"`
				}
				if err := c.Do(cmd.Context(), "GET", "/backups", nil, &st); err != nil {
					return err
				}
				if st.Running {
					fmt.Fprint(stderr, ".")
					continue
				}
				fmt.Fprintln(stderr)
				if st.LastError != "" {
					return fmt.Errorf("the backup failed: %s", st.LastError)
				}
				if len(st.Backups) > 0 {
					fmt.Printf("Made %s (%s)\n", st.Backups[0].Name, sizeText(st.Backups[0].Size))
				}
				return nil
			}
		},
	}
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "start it and return")
	return cmd
}

func backupDownloadCmd() *cobra.Command {
	var out string
	cmd := &cobra.Command{
		Use:     "download NAME",
		Short:   "Download a backup",
		Example: `  capiflow admin backup download capiflow-20261214-030000.tar.gz -o ~/backups/`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			resp, err := c.Stream(cmd.Context(), "GET", "/backups/"+url.PathEscape(args[0]), nil, "")
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			dst := args[0]
			if out != "" {
				dst = out
				if st, err := os.Stat(out); err == nil && st.IsDir() {
					dst = filepath.Join(out, args[0])
				}
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			n, err := io.Copy(f, resp.Body)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(stderr, "Wrote %s (%s)\n", dst, sizeText(n))
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "output", "o", "", "file or folder to write (default: the backup's name here)")
	return cmd
}

func backupDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a backup",
		Example: `  capiflow admin backup delete capiflow-20261214-030000.tar.gz`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", "/backups/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Println("Deleted", args[0])
			return nil
		},
	}
}

// retentionText says in words which backups are kept.
func retentionText(keep, days int) string {
	switch {
	case keep > 0 && days > 0:
		return fmt.Sprintf("the newest %d are kept, none for more than %d days", keep, days)
	case keep > 0:
		return fmt.Sprintf("the newest %d are kept", keep)
	case days > 0:
		return fmt.Sprintf("kept for %d days", days)
	}
	return "all are kept (no limit)"
}

func backupSettingsCmd() *cobra.Command {
	var schedule string
	var keep, days int
	var off bool
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "Show or change when backups are made and how long they are kept",
		Long: `Without flags, shows the schedule and the retention. With flags, changes
them at once (no restart) and the server remembers them.

The schedule is cron in the server's time: minute hour day month weekday.
A backup is deleted when it is past the count (--keep) or older than
--keep-days; 0 turns that limit off. The newest backup is never deleted.`,
		Example: `  capiflow admin backup settings
  capiflow admin backup settings --schedule "30 2 * * *"      # every day at 02:30
  capiflow admin backup settings --schedule "0 4 * * 0" --keep-days 60 --keep 0
  capiflow admin backup settings --off`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connectServer()
			if err != nil {
				return err
			}
			var cur struct {
				Schedule string     `json:"schedule"`
				Next     *time.Time `json:"next"`
				Keep     int        `json:"keep"`
				KeepDays int        `json:"keepDays"`
			}
			if err := c.Do(cmd.Context(), "GET", "/backups", nil, &cur); err != nil {
				return err
			}
			f := cmd.Flags()
			if f.Changed("schedule") || f.Changed("keep") || f.Changed("keep-days") || off {
				in := map[string]any{"schedule": cur.Schedule, "keep": cur.Keep, "keepDays": cur.KeepDays}
				if f.Changed("schedule") {
					in["schedule"] = schedule
				}
				if off {
					in["schedule"] = ""
				}
				if f.Changed("keep") {
					in["keep"] = keep
				}
				if f.Changed("keep-days") {
					in["keepDays"] = days
				}
				cur.Next = nil
				if err := c.Do(cmd.Context(), "PUT", "/backups/settings", in, &cur); err != nil {
					return err
				}
			}
			sched := "off"
			if cur.Schedule != "" {
				sched = cur.Schedule
				if cur.Next != nil {
					sched += " (next " + cur.Next.Local().Format("2006-01-02 15:04") + ")"
				}
			}
			fmt.Printf("Schedule: %s\nRetention: %s\n", sched, retentionText(cur.Keep, cur.KeepDays))
			return nil
		},
	}
	cmd.Flags().StringVar(&schedule, "schedule", "", "when to make backups (cron, server time)")
	cmd.Flags().BoolVar(&off, "off", false, "turn scheduled backups off")
	cmd.Flags().IntVar(&keep, "keep", 0, "newest backups kept (0: no limit by count)")
	cmd.Flags().IntVar(&days, "keep-days", 0, "days a backup is kept (0: no limit by age)")
	return cmd
}
