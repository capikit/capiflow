// Package autodeploy applies a folder of YAML files when they change: drop a
// file in, and what it describes is created or updated without running a
// command.
//
// Files directly in the folder go to the oldest workspace; files in a
// subfolder go to the workspace with that name (or id). A file may hold
// several documents separated by ---. What changed is applied tables first,
// then workflows, then apps, whatever file each is in, so that each finds what
// it uses. It is done the way capiflow apply does it, through the server's own
// REST API, acting as the workspace's owner (the activity log says via
// "manifests"); workflows are also published, so their triggers run. A
// document of a capibox (kind: container…) is refused: capibox applies it.
// Deleting a file deletes nothing: delete the table, the workflow or the app
// itself.
package autodeploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/manifest"
)

// Applier applies one document in a workspace and says what it did.
type Applier func(ctx context.Context, ws domain.Workspace, data []byte) (string, error)

// Workspaces lists the workspaces files can go to.
type Workspaces func(ctx context.Context) ([]domain.Workspace, error)

// File is the state of one file in the folder.
type File struct {
	Path      string `json:"path"` // relative to the folder
	Workspace string `json:"workspace,omitempty"`
	wsID      string
	Status    string    `json:"status"` // applied | error
	Messages  []string  `json:"messages,omitempty"`
	Error     string    `json:"error,omitempty"`
	AppliedAt time.Time `json:"appliedAt"`
	hash      string
}

// Watcher applies the folder's files when they change.
type Watcher struct {
	Dir        string
	Apply      Applier
	Workspaces Workspaces
	Log        *slog.Logger
	// Every is how often the folder is read (default 10s); a file that
	// failed is tried again at most once a minute, or when it changes.
	Every time.Duration

	mu    sync.Mutex
	files map[string]*File
	last  time.Time
}

// Files reports the files seen, by path.
func (w *Watcher) Files() []File {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]File, 0, len(w.files))
	for _, f := range w.files {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// FilesFor counts the files applied to a workspace.
func (w *Watcher) FilesFor(workspaceID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, f := range w.files {
		if f.wsID == workspaceID {
			n++
		}
	}
	return n
}

// LastScan is when the folder was last read.
func (w *Watcher) LastScan() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

// Run reads the folder until ctx ends. It creates the folder (0700) if it
// is missing, so its place is obvious.
func (w *Watcher) Run(ctx context.Context) {
	if err := os.MkdirAll(w.Dir, 0o700); err != nil {
		w.Log.Warn("manifests folder", "dir", w.Dir, "error", err)
		return
	}
	every := w.Every
	if every <= 0 {
		every = 10 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		w.Scan(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// changed is a file to apply.
type changed struct {
	path, hash string
	ws         domain.Workspace
	docs       []document
}

// document is one of the documents of a file, and what applying it did.
type document struct {
	text []byte
	turn int // the place of its kind in the order they are applied in
	said string
	err  error
}

// Scan applies new and changed files once.
func (w *Watcher) Scan(ctx context.Context) {
	wss, err := w.Workspaces(ctx)
	if err != nil {
		w.Log.Warn("manifests: list workspaces", "error", err)
		return
	}
	files := w.read(wss)
	type step struct {
		ws domain.Workspace
		*document
	}
	var steps []step
	for _, f := range files {
		for i := range f.docs {
			if f.docs[i].err == nil {
				steps = append(steps, step{f.ws, &f.docs[i]})
			}
		}
	}
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].turn < steps[j].turn })
	for _, s := range steps {
		s.said, s.err = w.Apply(ctx, s.ws, s.text)
		if ctx.Err() != nil {
			return // the server stops: these files are read again when it starts
		}
	}
	for _, f := range files {
		said, err := f.result()
		if err != nil {
			w.Log.Warn("manifests: not applied", "file", f.path, "workspace", f.ws.Name, "error", err)
		} else {
			w.Log.Info("manifests: applied", "file", f.path, "workspace", f.ws.Name, "result", strings.Join(said, "; "))
		}
		w.record(f.path, f.ws, f.hash, said, err)
	}
}

// read gives the files that must be applied, in the order of their paths. It
// notes the ones that cannot be, and forgets those that are not there any more.
func (w *Watcher) read(wss []domain.Workspace) []*changed {
	var out []*changed
	seen := map[string]bool{}
	_ = filepath.WalkDir(w.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(w.Dir, p)
		if d.IsDir() {
			if rel != "." && (strings.HasPrefix(d.Name(), ".") || strings.Count(rel, string(os.PathSeparator)) >= 1) {
				return filepath.SkipDir // one level of workspace folders
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if (ext != ".yaml" && ext != ".yml") || strings.HasPrefix(d.Name(), ".") || !d.Type().IsRegular() {
			return nil
		}
		rel = filepath.ToSlash(rel)
		seen[rel] = true
		data, err := os.ReadFile(p)
		if err != nil {
			w.record(rel, domain.Workspace{}, "", nil, err)
			return nil
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		if !w.due(rel, hash) {
			return nil
		}
		ws, err := pick(wss, rel)
		if err != nil {
			w.record(rel, domain.Workspace{}, hash, nil, err)
			return nil
		}
		out = append(out, &changed{path: rel, hash: hash, ws: ws, docs: documents(data, p)})
		return nil
	})
	w.mu.Lock()
	defer w.mu.Unlock()
	w.last = time.Now().UTC()
	for p := range w.files {
		if !seen[p] {
			delete(w.files, p) // deleting a file deletes nothing
		}
	}
	return out
}

// documents cuts a file into its documents. The ones that nobody applies here
// say why.
func documents(data []byte, file string) []document {
	var out []document
	for _, part := range manifest.Split(data) {
		doc := document{text: part.Placed()}
		kind, err := manifest.Kind(doc.text)
		if kind == manifest.ForCapibox {
			err = manifest.OfCapibox(doc.text, file)
		}
		doc.turn, doc.err = manifest.Rank(kind), err
		out = append(out, doc)
	}
	return out
}

// result is what applying the documents of a file did, and what was refused.
func (f *changed) result() ([]string, error) {
	if len(f.docs) == 0 {
		return []string{"there is nothing in the file"}, nil
	}
	var said, bad []string
	for i, d := range f.docs {
		switch {
		case d.err == nil:
			said = append(said, d.said)
		case len(f.docs) > 1:
			bad = append(bad, fmt.Sprintf("document %d: %s", i+1, d.err))
		default:
			bad = append(bad, d.err.Error())
		}
	}
	if len(bad) > 0 {
		return said, errors.New(strings.Join(bad, "; "))
	}
	return said, nil
}

// due says whether a file must be applied: new, changed, or failed more
// than a minute ago (what it needed may exist now).
func (w *Watcher) due(rel, hash string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	f, ok := w.files[rel]
	if !ok || f.hash != hash {
		return true
	}
	return f.Status == "error" && time.Since(f.AppliedAt) > time.Minute
}

func (w *Watcher) record(rel string, ws domain.Workspace, hash string, msgs []string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.files == nil {
		w.files = map[string]*File{}
	}
	f := &File{Path: rel, Workspace: ws.Name, wsID: ws.ID, Status: "applied", Messages: msgs, AppliedAt: time.Now().UTC(), hash: hash}
	if err != nil {
		f.Status, f.Error = "error", err.Error()
	}
	w.files[rel] = f
}

// pick finds the workspace of a file: its folder's name (or id), or the
// oldest workspace for files at the top.
func pick(wss []domain.Workspace, rel string) (domain.Workspace, error) {
	dir, _, found := strings.Cut(rel, "/")
	if !found {
		if len(wss) == 0 {
			return domain.Workspace{}, errors.New("there is no workspace yet")
		}
		return wss[0], nil
	}
	for _, ws := range wss {
		if ws.ID == dir {
			return ws, nil
		}
	}
	var match []domain.Workspace
	for _, ws := range wss {
		if strings.EqualFold(ws.Name, dir) {
			match = append(match, ws)
		}
	}
	switch len(match) {
	case 1:
		return match[0], nil
	case 0:
		return domain.Workspace{}, fmt.Errorf("no workspace named %q (name the folder after a workspace, or use its id)", dir)
	}
	return domain.Workspace{}, fmt.Errorf("%d workspaces are named %q: name the folder with the workspace's id", len(match), dir)
}
