package autodeploy

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

// call is one document that was applied: the workspace it went to and its
// first line.
type call struct{ ws, doc string }

func rig(t *testing.T, fail func(doc string) error) (*Watcher, *[]call) {
	calls := &[]call{}
	w := &Watcher{Dir: t.TempDir(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Workspaces: func(context.Context) ([]domain.Workspace, error) {
			return []domain.Workspace{{ID: "w1", Name: "Main"}, {ID: "w2", Name: "Marketing"}}, nil
		},
		Apply: func(_ context.Context, ws domain.Workspace, data []byte) (string, error) {
			first, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
			if fail != nil {
				if err := fail(first); err != nil {
					return "", err
				}
			}
			*calls = append(*calls, call{ws.ID, first})
			return first + " created", nil
		}}
	return w, calls
}

func write(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// file is what the watcher says of one file.
func file(t *testing.T, w *Watcher, path string) File {
	t.Helper()
	i := slices.IndexFunc(w.Files(), func(f File) bool { return f.Path == path })
	if i < 0 {
		t.Fatalf("%s was not seen", path)
	}
	return w.Files()[i]
}

func TestScanAppliesChangedFilesInOrder(t *testing.T) {
	w, calls := rig(t, nil)
	ctx := context.Background()
	write(t, w.Dir, "a-shop.yaml", "app: Shop\nslug: shop\n---\n# nothing\n---\ntable: orders\ncolumns: []\n")
	write(t, w.Dir, "daily.yaml", "workflow: Daily report\nsteps: []\n")
	write(t, w.Dir, "marketing/clients.yml", "table: clients\ncolumns: []\n")
	write(t, w.Dir, "marketing/old/deep.yaml", "table: deep\n")
	write(t, w.Dir, ".hidden/x.yaml", "table: hidden\n")
	write(t, w.Dir, "notes.txt", "ignored")
	w.Scan(ctx)
	// Tables before the workflows and those before the apps, whatever file
	// each is in; a subfolder's files go to the workspace of its name.
	want := []call{{"w1", "table: orders"}, {"w2", "table: clients"}, {"w1", "workflow: Daily report"}, {"w1", "app: Shop"}}
	if !slices.Equal(*calls, want) {
		t.Fatalf("applied %+v", *calls)
	}
	// What is said of a file follows the order of its documents.
	if f := file(t, w, "a-shop.yaml"); f.Status != "applied" || f.Workspace != "Main" || !slices.Equal(f.Messages, []string{"app: Shop created", "table: orders created"}) {
		t.Errorf("said %+v", f)
	}
	// Unchanged files are not applied again.
	w.Scan(ctx)
	if len(*calls) != 4 {
		t.Fatalf("applied again: %d", len(*calls))
	}
	write(t, w.Dir, "daily.yaml", "workflow: Weekly report\nsteps: []\n")
	w.Scan(ctx)
	if len(*calls) != 5 || (*calls)[4].doc != "workflow: Weekly report" {
		t.Fatalf("the change was not applied: %+v", *calls)
	}
	if len(w.Files()) != 3 || w.FilesFor("w1") != 2 || w.FilesFor("w2") != 1 || w.LastScan().IsZero() {
		t.Errorf("counted %d and %d of %+v, last read %v", w.FilesFor("w1"), w.FilesFor("w2"), w.Files(), w.LastScan())
	}
	// A file taken away is forgotten; what it made stays.
	if err := os.Remove(filepath.Join(w.Dir, "daily.yaml")); err != nil {
		t.Fatal(err)
	}
	w.Scan(ctx)
	if len(w.Files()) != 2 || len(*calls) != 5 {
		t.Errorf("files %+v, applied %d times", w.Files(), len(*calls))
	}
}

// What a capibox applies is refused, with the command that applies it; the
// rest of the file is applied.
func TestScanRefusesWhatIsOfACapibox(t *testing.T) {
	w, calls := rig(t, nil)
	write(t, w.Dir, "web.yaml", "kind: container\nname: web\n")
	write(t, w.Dir, "mixed.yaml", "table: orders\ncolumns: []\n---\nkind: Image\nname: site\n")
	w.Scan(t.Context())
	if f, want := file(t, w, "web.yaml"), "this is a container of capibox: capibox apply -f "+filepath.Join(w.Dir, "web.yaml"); f.Status != "error" || f.Error != want {
		t.Errorf("alone: %+v", f)
	}
	f := file(t, w, "mixed.yaml")
	if f.Status != "error" || !strings.HasPrefix(f.Error, "document 2: this is an image of capibox: capibox apply -f ") || !slices.Equal(f.Messages, []string{"table: orders created"}) {
		t.Errorf("with a table: %+v", f)
	}
	if want := []call{{"w1", "table: orders"}}; !slices.Equal(*calls, want) {
		t.Errorf("applied %+v", *calls)
	}
}

// A file of a new server waits for the first workspace, which it then goes to.
func TestScanBeforeThereIsAWorkspace(t *testing.T) {
	w, calls := rig(t, nil)
	var list []domain.Workspace
	w.Workspaces = func(context.Context) ([]domain.Workspace, error) { return list, nil }
	write(t, w.Dir, "top.yaml", "table: clients\n")
	w.Scan(t.Context())
	if f := file(t, w, "top.yaml"); f.Status != "error" || f.Error != "there is no workspace yet" || len(*calls) > 0 {
		t.Fatalf("%+v, applied %+v", f, *calls)
	}
	list = []domain.Workspace{{ID: "w1", Name: "Main"}}
	w.files["top.yaml"].AppliedAt = time.Now().Add(-2 * time.Minute) // it is tried again after a minute
	w.Scan(t.Context())
	if want := []call{{"w1", "table: clients"}}; !slices.Equal(*calls, want) || file(t, w, "top.yaml").Workspace != "Main" {
		t.Fatalf("applied %+v: %+v", *calls, file(t, w, "top.yaml"))
	}
}

func TestScanReportsErrors(t *testing.T) {
	w, calls := rig(t, func(doc string) error {
		if strings.Contains(doc, "bad") {
			return errors.New("steps: there is no step type bad")
		}
		return nil
	})
	write(t, w.Dir, "unknown/x.yaml", "table: a\n")
	write(t, w.Dir, "bad.yaml", "workflow: bad\n")
	write(t, w.Dir, "two.yaml", "workflow: good\n---\nworkflow: bad\n")
	write(t, w.Dir, "text.yaml", "just words\n")
	write(t, w.Dir, "broken.yaml", "table: a\n---\n{\n")
	write(t, w.Dir, "empty.yaml", "# nothing yet\n")
	w.Scan(t.Context())
	for path, want := range map[string]string{
		"unknown/x.yaml": `no workspace named "unknown"`,
		"bad.yaml":       "steps: there is no step type bad",
		"two.yaml":       "document 2: steps: there is no step type bad",
		"text.yaml":      "the file must start with workflow:, app: or table:",
		"broken.yaml":    "document 2: not valid YAML",
	} {
		if f := file(t, w, path); f.Status != "error" || !strings.HasPrefix(f.Error, want) {
			t.Errorf("%s: %+v", path, f)
		}
	}
	if f := file(t, w, "two.yaml"); !slices.Equal(f.Messages, []string{"workflow: good created"}) {
		t.Errorf("what was made before the error is not said: %+v", f)
	}
	if f := file(t, w, "empty.yaml"); f.Status != "applied" || !slices.Equal(f.Messages, []string{"there is nothing in the file"}) {
		t.Errorf("an empty file: %+v", f)
	}
	// A file that failed waits a minute, and is then tried again.
	n := len(*calls)
	w.Scan(t.Context())
	if len(*calls) != n {
		t.Errorf("tried again at once: %+v", *calls)
	}
	w.files["two.yaml"].AppliedAt = time.Now().Add(-2 * time.Minute)
	w.Scan(t.Context())
	if len(*calls) != n+1 {
		t.Errorf("after a minute: %+v", *calls)
	}
}

// Nothing is applied, nor said of the files, when the workspaces cannot be
// read or the server stops.
func TestScanStops(t *testing.T) {
	w, calls := rig(t, nil)
	write(t, w.Dir, "a.yaml", "table: a\n---\ntable: b\n")
	all := w.Workspaces
	w.Workspaces = func(context.Context) ([]domain.Workspace, error) { return nil, errors.New("closed") }
	w.Scan(t.Context())
	if len(*calls) != 0 || len(w.Files()) != 0 {
		t.Errorf("applied %+v, files %+v", *calls, w.Files())
	}
	w.Workspaces = all
	ctx, stop := context.WithCancel(t.Context())
	stop()
	w.Scan(ctx)
	if len(*calls) != 1 || len(w.Files()) != 0 {
		t.Errorf("applied %+v, files %+v", *calls, w.Files())
	}
}

// The folder is made when it is not there, and read until the server stops.
func TestRun(t *testing.T) {
	w, calls := rig(t, nil)
	w.Dir = filepath.Join(w.Dir, "manifests")
	w.Every = 5 * time.Millisecond
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { w.Run(ctx); close(ended) }()
	for end := time.Now().Add(5 * time.Second); w.LastScan().IsZero() && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	write(t, w.Dir, "clients.yaml", "table: clients\n")
	for end := time.Now().Add(5 * time.Second); w.FilesFor("w1") == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
	}
	stop()
	<-ended
	if len(*calls) != 1 {
		t.Errorf("applied %+v", *calls)
	}
	// A folder that cannot be made is not read.
	write(t, w.Dir, "file", "")
	w.Dir, w.last = filepath.Join(w.Dir, "file"), time.Time{}
	w.Run(t.Context())
	if !w.LastScan().IsZero() {
		t.Error("read what is not a folder")
	}
}

// Which workspace a file goes to.
func TestPick(t *testing.T) {
	list := []domain.Workspace{{ID: "w1", Name: "Main"}, {ID: "w2", Name: "Shop"}, {ID: "w3", Name: "shop"}}
	for rel, want := range map[string]string{"a.yaml": "w1", "MAIN/a.yaml": "w1", "w3/a.yaml": "w3"} {
		if ws, err := pick(list, rel); err != nil || ws.ID != want {
			t.Errorf("%s: %+v %v", rel, ws, err)
		}
	}
	if _, err := pick(list, "shop/a.yaml"); err == nil || !strings.Contains(err.Error(), "2 workspaces are named") {
		t.Errorf("two of the same name: %v", err)
	}
	if _, err := pick(nil, "a.yaml"); err == nil {
		t.Error("a workspace where there is none")
	}
}
