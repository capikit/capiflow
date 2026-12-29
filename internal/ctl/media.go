package ctl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/capikit/capiflow/internal/media"
)

func mediaCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:     "media",
		Aliases: []string{"picture", "pictures", "images"},
		Short:   "The pictures the workspace's apps use: list, upload and delete them",
		Long: `Lists the pictures kept for the apps of the workspace (PNG, JPEG, GIF or WebP, up to
10 MB each). Each has an address to put in an image block, a card or a background.
Anyone who has the address can see the picture: a public app needs that.`,
		Example: `  capiflow app media
  capiflow app media upload logo.png banner.jpg
  capiflow app media delete logo.png`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.pictures(cmd.Context())
			if err != nil {
				return err
			}
			return render(output, list, func(t *table) {
				t.head("NAME", "TYPE", "SIZE", "ADDRESS", "ID", "UPLOADED")
				for _, m := range list {
					t.row(m.Name, m.Type, sizeText(m.Size), m.URL, m.ID, ago(m.CreatedAt))
				}
			})
		},
	}
	outputFlag(cmd, &output)
	cmd.AddCommand(mediaUploadCmd(), mediaDeleteCmd())
	return cmd
}

func (c *Client) pictures(ctx context.Context) ([]media.Item, error) {
	var list []media.Item
	return list, c.Do(ctx, "GET", c.ws("/media"), nil, &list)
}

func mediaUploadCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "upload FILE...",
		Aliases: []string{"add", "create"},
		Short:   "Upload pictures and print their addresses",
		Example: `  capiflow app media upload logo.png banner.jpg`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			for _, file := range args {
				it, err := c.upload(cmd.Context(), file)
				if err != nil {
					return fmt.Errorf("%s: %w", file, err)
				}
				fmt.Printf("%s uploaded: %s\n", it.Name, it.URL)
			}
			return nil
		},
	}
}

func (c *Client) upload(ctx context.Context, file string) (media.Item, error) {
	var it media.Item
	f, err := os.Open(file)
	if err != nil {
		return it, err
	}
	defer f.Close()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filepath.Base(file))
	if err != nil {
		return it, err
	}
	// One byte more than the server takes, so that it says the file is too big.
	if _, err := io.Copy(part, io.LimitReader(f, media.MaxFileBytes+1)); err != nil {
		return it, err
	}
	if err := form.Close(); err != nil {
		return it, err
	}
	resp, err := c.Stream(ctx, "POST", c.ws("/media"), &body, form.FormDataContentType())
	if err != nil {
		return it, err
	}
	defer resp.Body.Close()
	return it, json.NewDecoder(resp.Body).Decode(&it)
}

func mediaDeleteCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete NAME|ID",
		Short: "Delete a picture (the apps that show it lose it)",
		Example: `  capiflow app media delete old-logo.png
  capiflow app media delete 3f9c... --yes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := connect()
			if err != nil {
				return err
			}
			list, err := c.pictures(cmd.Context())
			if err != nil {
				return err
			}
			it, err := named(list, args[0], kindOfThing{"picture", "pictures", "capiflow app media"},
				func(m media.Item) (string, []string) { return m.ID, []string{m.Name} })
			if err != nil {
				return err
			}
			if err := confirmDelete(yes, "the picture", it.Name); err != nil {
				return err
			}
			if err := c.Do(cmd.Context(), "DELETE", c.ws("/media/"+url.PathEscape(it.ID)), nil, nil); err != nil {
				return err
			}
			fmt.Printf("Deleted picture %q.\n", it.Name)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "do not ask")
	return cmd
}
