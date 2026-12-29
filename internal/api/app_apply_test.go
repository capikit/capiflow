package api

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/media"
)

// Applying an app file twice writes nothing the second time, and says so;
// the answer of apply and of diff is the same one.
func TestApplyAnUnchangedApp(t *testing.T) {
	f := ctlServer(t)
	file := filepath.Join(t.TempDir(), "prices.yaml")
	write := func(title string) {
		t.Helper()
		body := "app: Prices\nslug: prices\npages:\n  - title: " + title + "\n    blocks:\n      - type: text\n        with: {text: Hello}\n"
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	app := func() domain.App {
		t.Helper()
		var a domain.App
		if code := f.get(t, "/apps/prices", &a); code != 200 {
			t.Fatalf("GET /apps/prices: %d", code)
		}
		return a
	}
	write("Home")
	has(t, ctlOK(t, "apply", "-f", file), `app "prices" created, at `+f.server+"/apps/")
	before := app()
	has(t, ctlOK(t, "apply", "-f", file), `app "prices" unchanged, at `+f.server+"/apps/"+before.ID)
	if after := app(); !after.UpdatedAt.Equal(before.UpdatedAt) {
		t.Errorf("an unchanged app was written again: %v then %v", before.UpdatedAt, after.UpdatedAt)
	}
	has(t, ctlOK(t, "diff", "-f", file), `app "prices" unchanged`)

	write("Start")
	has(t, ctlOK(t, "diff", "-f", file), `app "prices" would be updated`, "Start")
	has(t, ctlOK(t, "apply", "-f", file), `app "prices" updated, at `+f.server+"/apps/")
	if got := app().Pages[0].Title; got != "Start" {
		t.Errorf("the page after the change: %q", got)
	}
}

// A picture is deleted only by who says yes, and the answer names it.
func TestDeleteAPictureAsksFirst(t *testing.T) {
	f := ctlServer(t)
	var pic bytes.Buffer
	if err := png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "logo.png")
	if err := os.WriteFile(file, pic.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	ctlOK(t, "app", "media", "upload", file)
	pictures := func() []media.Item {
		t.Helper()
		var list []media.Item
		f.get(t, "/media", &list)
		return list
	}
	list := pictures()
	if len(list) != 1 {
		t.Fatalf("uploaded: %+v", list)
	}
	ctlFails(t, "add --yes to delete", "app", "media", "delete", list[0].ID)
	if len(pictures()) != 1 {
		t.Fatal("the picture went without a yes")
	}
	ctlFails(t, `no picture named "sign.png"`, "app", "media", "delete", "sign.png", "--yes")
	if out := ctlOK(t, "app", "media", "delete", list[0].ID, "--yes"); !strings.Contains(out, `Deleted picture "logo.png".`) {
		t.Errorf("deleting: %s", out)
	}
	if len(pictures()) != 0 {
		t.Error("the picture is still there")
	}
}

// A mistake in one of several files stops them all before anything is made,
// and every mistake is said at once, with its file.
func TestAFileWithAMistakeStopsThemAll(t *testing.T) {
	f := ctlServer(t)
	dir := t.TempDir()
	args := []string{}
	for _, file := range [][2]string{
		{"a.yaml", "table: visits\ncolumns:\n  - { name: who, type: text }\n"},
		{"b.yaml", "table: broken: twice\n  columns: ["},
		{"c.yaml", "table: orders\ncolumns:\n  - { name: item, type: colour }\n"},
	} {
		path := filepath.Join(dir, file[0])
		if err := os.WriteFile(path, []byte(file[1]), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-f", path)
	}
	for _, command := range []string{"diff", "apply"} {
		out, err := ctlCLI(t, "", append([]string{command}, args...)...)
		if err == nil {
			t.Fatalf("%s: went on\n%s", command, out)
		}
		has(t, out+err.Error(), "b.yaml: not valid YAML")
	}
	var list []any
	if f.get(t, "/tables", &list); len(list) != 0 {
		t.Errorf("made all the same: %v", list)
	}
}
