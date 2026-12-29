package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/api"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/store"
	"github.com/capikit/capiflow/internal/userdata"
)

// The files of a run are applied with what the person it acts as may do
// now: one who left, or may only look, changes nothing any more.
func TestRunFilesActAsAPersonDoesNow(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	owner := &domain.User{Email: "ana@example.com", Name: "Ana Lima"}
	other := &domain.User{Email: "bruno@example.com", Name: "Bruno Reis"}
	for _, u := range []*domain.User{owner, other} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := st.CreateWorkspace(ctx, "Harbor Coffee", owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := newRunFiles(st)
	as := engine.Acting{WorkspaceID: ws.ID, WorkflowID: "wf", UserID: other.ID, Publisher: true}
	files := []nodes.File{{Name: "data.yaml", Data: []byte("table: orders\ncolumns:\n  - {name: item, type: text}\n")}}

	// While the server starts, a step waits for the API, and a run that
	// was stopped does not.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.Apply(stopped, as, files, nodes.FilesOpts{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("a stopped run: %v", err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	tables := userdata.New(t.TempDir())
	t.Cleanup(func() { tables.Close() })
	srv := api.New(api.Deps{Store: st, UserData: tables, Log: log})
	srv.Handler()
	f.serve(srv)
	f.serve(nil) // only the first counts

	refused := func(want string) {
		t.Helper()
		if got, err := f.Apply(ctx, as, files, nodes.FilesOpts{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("applied %v %v, want it refused with %q", got, err, want)
		}
	}
	const again = ": someone who may change it publishes the workflow again"
	refused("Bruno Reis, who published this workflow, is not in this workspace any more" + again)
	if err := st.UpsertMember(ctx, ws.ID, other.ID, domain.RoleViewer); err != nil {
		t.Fatal(err)
	}
	refused("Bruno Reis, who published this workflow, may not change this workspace" + again)
	as.Publisher = false
	refused("Bruno Reis, who is testing this workflow, may not change this workspace")
	as.UserID = "gone"
	refused("the person who is testing this workflow has no account here any more")

	as.UserID = other.ID
	if err := st.UpsertMember(ctx, ws.ID, other.ID, domain.RoleEditor); err != nil {
		t.Fatal(err)
	}
	if got, err := f.Apply(ctx, as, files, nodes.FilesOpts{DryRun: true}); err != nil || len(got) != 1 || got[0].Action != "created" {
		t.Fatalf("what would change: %+v %v", got, err)
	}
	if got, err := f.Apply(ctx, as, files, nodes.FilesOpts{}); err != nil || len(got) != 1 || !got[0].Changed() {
		t.Fatalf("applied: %+v %v", got, err)
	}
	now := time.Now()
	other.DisabledAt = &now
	if err := st.UpdateAccount(ctx, *other); err != nil {
		t.Fatal(err)
	}
	refused("Bruno Reis, who is testing this workflow, is not in this workspace any more")
}

// sides are the two places that files are applied to, and what each was asked.
type sides struct {
	asked  []string
	refuse map[string]error // by "here", "there", when nothing would change yet
	broken error            // of the capibox, when it changes
}

func (s *sides) at(where string) func(context.Context, []nodes.File, bool) ([]nodes.Applied, error) {
	return func(_ context.Context, files []nodes.File, dryRun bool) ([]nodes.Applied, error) {
		if dryRun {
			where := where + "?"
			s.asked = append(s.asked, where)
			if err := s.refuse[where[:len(where)-1]]; err != nil {
				return nil, err
			}
		} else if s.asked = append(s.asked, where); where == "there" && s.broken != nil {
			return []nodes.Applied{{File: files[0].Name, Kind: "volume", Name: "data", Action: "created"}}, s.broken
		}
		var out []nodes.Applied
		for _, f := range files {
			first, _, _ := strings.Cut(strings.TrimSpace(string(f.Data)), "\n")
			kind, name, _ := strings.Cut(first, ": ")
			out = append(out, nodes.Applied{File: f.Name, Kind: kind, Name: name, Action: "created"})
		}
		return out, nil
	}
}

// A repository may describe containers and workflows together: the first go to
// the capibox and the others stay here, both checked before anything changes,
// the capibox first. What happened names the files as people know them.
func TestFilesForBothSides(t *testing.T) {
	files := []nodes.File{
		{Name: "shop.yaml", Data: []byte("# the shop\n---\nkind: volume\nname: data\n---\nworkflow: Orders\nsteps: []\n---\nkind: container\nname: shop\n")},
		{Name: "orders.yaml", Data: []byte("table: orders\n")},
		{Name: "net.yaml", Data: []byte("kind: network\nname: inside\n")},
	}
	told := func(done []nodes.Applied) string {
		var out []string
		for _, a := range done {
			out = append(out, a.File+" "+a.Kind+":"+a.Name)
		}
		return strings.Join(out, ", ")
	}
	const all = "shop.yaml kind:volume, shop.yaml kind:container, net.yaml kind:network, shop.yaml workflow:Orders, orders.yaml table:orders"

	s := &sides{}
	done, err := applyBoth(t.Context(), files, nodes.FilesOpts{Capibox: s.at("there")}, s.at("here"))
	if err != nil || told(done) != all || strings.Join(s.asked, " ") != "there? here? there here" {
		t.Errorf("%v %s\nasked %v", err, told(done), s.asked)
	}
	s = &sides{}
	done, err = applyBoth(t.Context(), files, nodes.FilesOpts{DryRun: true, Capibox: s.at("there")}, s.at("here"))
	if err != nil || told(done) != all || strings.Join(s.asked, " ") != "there? here?" {
		t.Errorf("only checking: %v %s\nasked %v", err, told(done), s.asked)
	}

	// What is wrong on both sides is said at once, and nothing changes.
	s = &sides{refuse: map[string]error{"here": errors.New("orders.yaml: no such type"), "there": errors.New("net.yaml: no such field")}}
	_, err = applyBoth(t.Context(), files, nodes.FilesOpts{Capibox: s.at("there")}, s.at("here"))
	if err == nil || !strings.Contains(err.Error(), "no such type") || !strings.Contains(err.Error(), "no such field") || strings.Join(s.asked, " ") != "there? here?" {
		t.Errorf("wrong on both sides: %v, asked %v", err, s.asked)
	}
	// A capibox that stops half way: what it did is said, and nothing here
	// changes, which may need the rest.
	s = &sides{broken: errors.New("container/shop: no such image")}
	done, err = applyBoth(t.Context(), files, nodes.FilesOpts{Capibox: s.at("there")}, s.at("here"))
	if err == nil || told(done) != "shop.yaml volume:data" || strings.Join(s.asked, " ") != "there? here? there" {
		t.Errorf("stopped half way: %v %s, asked %v", err, told(done), s.asked)
	}

	// Files of one side only ask that one, and those for a capibox need one.
	s = &sides{}
	if done, err = applyBoth(t.Context(), files[1:2], nodes.FilesOpts{}, s.at("here")); err != nil || told(done) != "orders.yaml table:orders" || strings.Join(s.asked, " ") != "here" {
		t.Errorf("only here: %v %s, asked %v", err, told(done), s.asked)
	}
	s = &sides{}
	if done, err = applyBoth(t.Context(), files[2:], nodes.FilesOpts{Capibox: s.at("there")}, s.at("here")); err != nil || told(done) != "net.yaml kind:network" || strings.Join(s.asked, " ") != "there? there" {
		t.Errorf("only there: %v %s, asked %v", err, told(done), s.asked)
	}
	s = &sides{}
	if _, err = applyBoth(t.Context(), files, nodes.FilesOpts{}, s.at("here")); err == nil || !strings.HasPrefix(err.Error(), "shop.yaml: ") || len(s.asked) != 0 {
		t.Errorf("without a capibox: %v, asked %v", err, s.asked)
	}
}

// The line of a mistake is the one of the file, also in a document of several.
func TestSharedFilesKeepTheirLines(t *testing.T) {
	own, there, from := share([]nodes.File{{Name: "a.yaml", Data: []byte("kind: volume\nname: data\n---\nworkflow: Orders\nsteps: []\n")}, {Name: "b.yaml", Data: []byte("kind: [")}})
	if len(own) != 2 || len(there) != 1 || own[0].Name != "a.yaml, document 2" || from["a.yaml, document 2"] != "a.yaml" {
		t.Fatalf("%+v %+v %v", own, there, from)
	}
	if n := strings.Count(string(own[0].Data[:strings.Index(string(own[0].Data), "workflow:")]), "\n"); n != 3 {
		t.Errorf("the second document begins %d lines down, not 3", n)
	}
	// What cannot be read is said by who reads it here.
	if string(own[1].Data) != "kind: [" || own[1].Name != "b.yaml" {
		t.Errorf("%+v", own[1])
	}
}
