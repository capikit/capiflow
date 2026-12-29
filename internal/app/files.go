package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/capikit/capiflow/internal/api"
	"github.com/capikit/capiflow/internal/ctl"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/manifest"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/store"
)

// runFiles applies the YAML files of running workflows through the server's
// own API, the way capiflow apply does: a step changes what the person it acts
// as may change by hand now, checked, refused and audited in one place.
type runFiles struct {
	store *store.Store
	once  sync.Once
	ready chan struct{} // closed once srv is set
	srv   *api.Server
}

func newRunFiles(st *store.Store) *runFiles { return &runFiles{store: st, ready: make(chan struct{})} }

// serve gives it the API. The engine starts first (runs left waiting go on
// while the server starts), so a step may ask a little before.
func (f *runFiles) serve(srv *api.Server) {
	f.once.Do(func() { f.srv = srv; close(f.ready) })
}

// startWait is how long a step waits for the API while the server starts.
const startWait = time.Minute

func (f *runFiles) Apply(ctx context.Context, as engine.Acting, files []nodes.File, opt nodes.FilesOpts) ([]nodes.Applied, error) {
	select {
	case <-f.ready:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(startWait):
		return nil, domain.ErrUnavailable
	}
	person, err := f.person(ctx, as)
	if err != nil {
		return nil, err
	}
	run := api.Run{WorkflowID: as.WorkflowID, ExecutionID: as.ExecutionID, Step: as.Step, Callers: as.Callers, Assistant: as.Assistant}
	c := ctl.NewInProcess(as.WorkspaceID, f.srv.InProcessRun(person, run))
	return applyBoth(ctx, files, opt, func(ctx context.Context, own []nodes.File, dryRun bool) ([]nodes.Applied, error) {
		return ctl.ApplyFiles(ctx, c, own, dryRun)
	})
}

// applying makes what files say, or with dryRun says what would change.
type applying func(ctx context.Context, files []nodes.File, dryRun bool) ([]nodes.Applied, error)

// applyBoth applies the documents that belong to a capibox there, and the
// others here. Both sides are checked before anything changes, and the
// capibox goes first: a workflow may ask for what the files make in it.
func applyBoth(ctx context.Context, files []nodes.File, opt nodes.FilesOpts, here applying) ([]nodes.Applied, error) {
	own, there, from := share(files)
	if len(there) == 0 {
		return here(ctx, own, opt.DryRun)
	}
	if opt.Capibox == nil {
		return nil, fmt.Errorf("%s: what begins with kind: belongs to a capibox, and none is reached from here", from[there[0].Name])
	}
	both := func(dryRun bool) ([]nodes.Applied, error) {
		done, err := opt.Capibox(ctx, there, dryRun)
		if len(own) > 0 && (err == nil || dryRun) { // checking, all that is wrong is said at once
			more, wrong := here(ctx, own, dryRun)
			done, err = append(done, more...), errors.Join(err, wrong)
		}
		for i := range done {
			if name, ok := from[done[i].File]; ok {
				done[i].File = name
			}
		}
		return done, err
	}
	would, err := both(true)
	if err != nil || opt.DryRun {
		return would, err
	}
	return both(false)
}

// share divides the documents of the files between this workspace and a
// capibox. Each document of a file that has several is a file of its own then,
// named as people find it there; from has the name of the file it came from.
func share(files []nodes.File) (own, there []nodes.File, from map[string]string) {
	from = map[string]string{}
	for _, f := range files {
		docs := manifest.Split(f.Data)
		mixed := false
		for _, d := range docs {
			mixed = mixed || forCapibox(d)
		}
		if !mixed {
			own = append(own, f)
			continue
		}
		for i, d := range docs {
			name := f.Name
			if len(docs) > 1 {
				name = fmt.Sprintf("%s, document %d", f.Name, i+1)
			}
			from[name] = f.Name
			one := nodes.File{Name: name, Data: d.Placed()}
			if forCapibox(d) {
				there = append(there, one)
			} else {
				own = append(own, one)
			}
		}
	}
	return own, there, from
}

func forCapibox(d manifest.Document) bool {
	kind, err := manifest.Kind(d.Text)
	return err == nil && kind == manifest.ForCapibox
}

// person is who the step acts as, as they are now. The API checks their
// role on every request; here is said why, in the words of a workflow, when
// they may change nothing any more.
func (f *runFiles) person(ctx context.Context, as engine.Acting) (domain.User, error) {
	what, again := "is testing this workflow", ""
	if as.Publisher {
		what, again = "published this workflow", ": someone who may change it publishes the workflow again"
	}
	u, err := f.store.UserByID(ctx, as.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		return u, fmt.Errorf("the person who %s has no account here any more%s", what, again)
	}
	if err != nil {
		return u, err
	}
	role, err := f.store.MemberRole(ctx, as.WorkspaceID, u.ID)
	switch {
	case err != nil && !errors.Is(err, domain.ErrNotFound):
		return u, err
	case err != nil || u.Disabled():
		return u, fmt.Errorf("%s, who %s, is not in this workspace any more%s", u.Name, what, again)
	case !role.Can(domain.ActEdit):
		return u, fmt.Errorf("%s, who %s, may not change this workspace%s", u.Name, what, again)
	}
	return u, nil
}
