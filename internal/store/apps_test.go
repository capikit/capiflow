package store

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/domain"
)

// An app may have an address of its own, which no other app of the server has,
// whatever their workspaces. Saving an app does not change it.
func TestAppDomain(t *testing.T) { checkAppDomain(t, newStore(t)) }

func TestAppDomainElsewhere(t *testing.T) { checkAppDomain(t, elsewhere(t)) }

func checkAppDomain(t *testing.T, st *Store) {
	ctx := context.Background()
	id := strconv.FormatInt(time.Now().UnixNano(), 36)
	one, two, host := "one-"+id, "two-"+id, "shop-"+id+".example.com"
	add := func(ws, name string) domain.App {
		t.Helper()
		a, err := st.SaveApp(ctx, domain.App{WorkspaceID: ws, Name: name, Domain: "typed.example.com", Pages: []domain.AppPage{text("Home", "", "a")}})
		must(t, err)
		if a.Domain != "" {
			t.Fatalf("a new app has the address %s", a.Domain)
		}
		return a
	}
	shop, clients, far := add(one, "Shop"), add(one, "Clients"), add(two, "Shop")
	must(t, st.SetAppDomain(ctx, one, shop.ID, host))
	for _, a := range []domain.App{clients, far} {
		if err := st.SetAppDomain(ctx, a.WorkspaceID, a.ID, host); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), host+" is already") {
			t.Errorf("the address of another app: %v", err)
		}
	}
	if err := st.SetAppDomain(ctx, one, far.ID, "far-"+host); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an app of another workspace: %v", err)
	}
	if a, err := st.AppAt(ctx, host); err != nil || a.ID != shop.ID || a.Domain != host || a.Name != "Shop" {
		t.Errorf("the app at %s: %+v %v", host, a, err)
	}
	if all, err := st.AppDomains(ctx); err != nil || all[host] != shop.ID {
		t.Errorf("the addresses: %v %v", all, err)
	}

	shop.Name, shop.Domain = "Harbor Coffee", ""
	if a, err := st.SaveApp(ctx, shop); err != nil || a.Domain != host || a.Name != "Harbor Coffee" {
		t.Errorf("saved without its address: %+v %v", a, err)
	}
	must(t, st.SetAppDomain(ctx, one, shop.ID, ""))
	if a, err := st.AppAt(ctx, host); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an address that was taken away: %+v %v", a, err)
	}
	must(t, st.SetAppDomain(ctx, two, far.ID, host))
	must(t, st.DeleteApp(ctx, two, far.ID))
	must(t, st.SetAppDomain(ctx, one, clients.ID, host))
}

// The forms and buttons of an app call a workflow by its id, whichever way it
// was named, and one that is not there yet by its name.
func TestAppsCallWorkflowsByID(t *testing.T) {
	ctx := context.Background()
	st := newStore(t)
	u, ws := seed(t, st)
	wf := &domain.Workflow{WorkspaceID: ws.ID, Name: "Send quote", CreatedBy: u.ID}
	must(t, st.CreateWorkflow(ctx, wf))
	button := func(calls string) domain.AppBlock {
		return domain.AppBlock{Type: "button", Props: map[string]any{"label": "Send", "workflow": calls}}
	}
	saved, err := st.SaveApp(ctx, domain.App{WorkspaceID: ws.ID, Name: "Quotes", Pages: []domain.AppPage{{Title: "Home", Blocks: []domain.AppBlock{button("Send quote"), button("Later")}}}})
	must(t, err)
	for _, how := range []func() (domain.App, error){
		func() (domain.App, error) { return st.App(ctx, ws.ID, "quotes") },
		func() (domain.App, error) { return st.App(ctx, ws.ID, saved.ID) },
		func() (domain.App, error) { return st.AppByID(ctx, saved.ID) },
		func() (domain.App, error) {
			list, err := st.ListApps(ctx, ws.ID)
			if len(list) != 1 {
				return domain.App{}, errors.New("not one app")
			}
			return list[0], err
		},
	} {
		a, err := how()
		if err != nil {
			t.Fatal(err)
		}
		if b := a.Pages[0].AllBlocks(); b[0].Props["workflow"] != wf.ID || b[1].Props["workflow"] != "Later" {
			t.Errorf("the buttons call %v and %v", b[0].Props["workflow"], b[1].Props["workflow"])
		}
	}
	if _, err := st.AppByID(ctx, "none"); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("an app that is not there: %v", err)
	}
	if _, err := st.SaveApp(ctx, domain.App{WorkspaceID: ws.ID, Name: "Quotes", Slug: "quotes", Pages: []domain.AppPage{text("Home", "", "a")}}); !errors.Is(err, domain.ErrInvalid) || !strings.Contains(err.Error(), "already called quotes") {
		t.Errorf("a second app of that name: %v", err)
	}
}
