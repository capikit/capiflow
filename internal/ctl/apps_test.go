package ctl

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/capikit/capiflow/internal/domain"
)

const (
	pricesApp = `{"id":"a1","slug":"prices","name":"Prices","projectId":"p1","description":"Of the day","access":"restricted","domain":"shop.example.com","updatedAt":"2026-12-01T12:00:00Z","theme":{"accent":"#0a84c6"},"pages":[{"title":"All","path":"","sections":[{"blocks":[{"type":"table"},{"type":"stat"}]}]},{"title":"One","path":"one","sections":[{"blocks":[{"type":"text"}]}]}]`
	ordersApp = `{"id":"a2","slug":"orders","name":"Orders","access":"internal","updatedAt":"2026-12-01T12:00:00Z","pages":[]}`
	twoApps   = "[" + pricesApp + "}," + ordersApp + "]"
)

func TestApps(t *testing.T) {
	answers := map[string]string{"GET ws/apps": twoApps, "GET ws/apps/a1": pricesApp + `,"url":"https://shop.example.com"}` + "\n" + pricesApp + "}", "GET ws/apps/a2": ordersApp, "GET ws/projects": twoProjects,
		"PUT ws/apps/a1": "{}", "POST ws/apps/a1/move": "{}", "DELETE ws/apps/a1": "204 "}
	srv := play(t, answers)
	s, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if out, _, err := run(t, "app"); err != nil || flat(out) != "SLUG NAME PROJECT OPEN TO PAGES CHANGED ADDRESS prices Prices Billing restricted 2 2026-12-01 shop.example.com orders Orders - internal 0 2026-12-01 "+s.Server+"/apps/a2" {
		t.Errorf("list: %v\n%s", err, out)
	}
	srv.took()
	if _, _, err := run(t, "apps", "ls", "--project", "Billing", "-o", "json"); err != nil || srv.took()[0] != "GET ws/apps?project=Billing" {
		t.Errorf("list of a project: %v", err)
	}
	out, _, err := run(t, "app", "show", "Prices")
	want := `Name:         Prices
Slug:         prices
Id:           a1
Project:      Billing
Description:  Of the day
Opens at:     https://shop.example.com
Open to:      restricted: the members of the workspace, and who has a personal link
Changed:      2026-12-01

Pages:
  All  /     2 blocks
  One  /one  1 block

As a file: capiflow app export prices
`
	if err != nil || out != want {
		t.Errorf("show: %v\n%s\nwant\n%s", err, out, want)
	}
	// Its own address does not open yet.
	if out, _, err := run(t, "app", "show", "a1"); err != nil || !strings.Contains(out, "\nAddress:      shop.example.com, where it does not open yet (capiflow app address prices says why)\nOpens at:     "+s.Server+"/apps/a1\n") {
		t.Errorf("show, with an address that does not open: %v\n%s", err, out)
	}
	if out, _, err := run(t, "app", "show", "orders", "-o", "yaml"); err != nil || !strings.Contains(out, "slug: orders\n") {
		t.Errorf("show for programs: %v\n%s", err, out)
	}

	// Who can open it changes, and nothing else: what the command does not
	// know goes back as it came.
	if out, _, err := run(t, "app", "access", "prices", "public"); err != nil || out != "The app \"Prices\" is now public: it opens to anyone who has the address.\n" {
		t.Errorf("access: %v %q", err, out)
	}
	if got := srv.sent(t, "PUT ws/apps/a1"); got["access"] != "public" || got["domain"] != "shop.example.com" || !reflect.DeepEqual(got["theme"], map[string]any{"accent": "#0a84c6"}) || len(got["pages"].([]any)) != 2 {
		t.Errorf("it sent %v", got)
	}
	checkChanges(t, srv, "app", []change{
		{"move prices --project Old", "POST ws/apps/a1/move", map[string]any{"projectId": "p2"}, "The app \"Prices\" is in the project Old now.\n"},
		{"move prices --no-project", "POST ws/apps/a1/move", map[string]any{"projectId": ""}, "The app \"Prices\" is in no project now.\n"},
	})
	atTerminal(t, "Prices", "no")
	if out, _, err := run(t, "app", "delete", "prices"); err != nil || out != "Deleted app \"Prices\".\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	srv.took()
	checkRefusals(t, "app", map[string]string{"delete prices": "nothing was deleted", "delete Nope": `no app named "Nope" (capiflow app lists them)`, "show Nope": `no app named "Nope"`, "access prices open": `an app is internal, restricted or public, not "open"`, "access Nope public": `no app named "Nope"`,
		"move prices": "say where: --project NAME, or --no-project", "move prices --no-project --project Old": "say where", "move prices --project Nope": `no project named "Nope"`, "move Nope --no-project": `no app named "Nope"`, "address Nope": `no app named "Nope"`,
		"link Nope": `no app named "Nope"`, "link create Nope --for Ana": `no app named "Nope"`, "link delete Nope 1": `no app named "Nope"`, "versions Nope": `no app named "Nope"`, "restore Nope 1": `no app named "Nope"`})
	for _, got := range srv.took() {
		if !strings.HasPrefix(got, "GET ") {
			t.Errorf("it did %s anyway", got)
		}
	}
	checkBroken(t, answers, "app", map[string]string{"": "GET ws/apps", "list": "GET ws/projects", "show orders": "GET ws/apps/a2", "show orders -o json": "GET ws/apps/a2", "show prices": "GET ws/projects", "access orders public": "GET ws/apps/a2", "access prices public": "PUT ws/apps/a1", "move prices --no-project": "POST ws/apps/a1/move", "delete prices --yes": "DELETE ws/apps/a1"})

	// Read on the server itself, the address is the path.
	if got := (&Client{Settings: Settings{Server: inProcess}}).opensAt(app{App: domain.App{ID: "a2"}}); got != "/apps/a2" {
		t.Errorf("in the server it opens at %q", got)
	}
}

// An app may have an address of its own; the server says how it is doing.
func TestAppAddress(t *testing.T) {
	const get, put = "GET ws/apps/a2/address", "PUT ws/apps/a2/address"
	answers := map[string]string{"GET ws/apps": twoApps, get: `{"domain":"","url":"","state":"off","https":"own"}` + "\n" + `{"domain":"shop.example.com","url":"","state":"error","message":"The certificate was refused.","https":"own"}`,
		put: `{"domain":"shop.example.com","url":"","state":"waiting","message":"The certificate is being asked for.","https":"own"}` + "\n" + `{"domain":"shop.example.com","url":"https://shop.example.com","state":"ok","https":"capibox"}` + "\n" + `{"domain":"","url":"","state":"off","https":"own"}`}
	srv := play(t, answers)
	s, _ := Load()
	none := "\"Orders\" has no address of its own: it opens at " + s.Server + "/apps/a2\nGive it one with: capiflow app address orders shop.example.com\n"
	if out, _, err := run(t, "app", "address", "orders"); err != nil || out != none {
		t.Errorf("none: %v\n%s", err, out)
	}
	checkChanges(t, srv, "app address", []change{
		{"orders shop.example.com", put, map[string]any{"domain": "shop.example.com"}, "Address:  shop.example.com\nState:    it does not open yet\nThe certificate is being asked for.\n"},
		{"orders https://shop.example.com/", put, map[string]any{"domain": "https://shop.example.com/"}, "Address:  https://shop.example.com\nState:    it works\n"},
		{"orders --none", put, map[string]any{"domain": ""}, none},
	})
	if out, _, err := run(t, "app", "address", "orders"); err != nil || out != "Address:  shop.example.com\nState:    it does not work\nThe certificate was refused.\n" {
		t.Errorf("one that does not work: %v\n%s", err, out)
	}
	if out, _, err := run(t, "app", "address", "orders", "-o", "json"); err != nil || !strings.Contains(out, `"state": "error"`) {
		t.Errorf("for programs: %v\n%s", err, out)
	}
	if out := printed(t, func() { (address{Domain: "x.example.com", State: "asleep"}).print(&Client{}, app{}) }); !strings.HasSuffix(out, "State:    asleep\n") {
		t.Errorf("a state it does not know:\n%s", out)
	}
	checkRefusals(t, "app address", map[string]string{"orders shop.example.com --none": "give the address or --none, not both"})
	answers[put] = refusing(422, "shop.example.com is already the address of another app of this server")
	play(t, answers)
	checkRefusals(t, "app address", map[string]string{"orders shop.example.com": "shop.example.com is already the address of another app of this server"})
}

func TestAppLinks(t *testing.T) {
	const links = "ws/apps/a1/links"
	answers := map[string]string{"GET ws/apps": twoApps, "GET " + links: `[{"id":"l1","label":"Ana","createdAt":"2026-12-01T12:00:00Z","lastUsedAt":"2026-12-02T12:00:00Z"},{"id":"l2","label":"Office","createdAt":"2026-12-01T12:00:00Z"}]`, "GET ws/apps/a2/links": "[]",
		"POST " + links: `{"link":{"id":"l3","label":"Ana"},"path":"/apps/a1#key=app_x","url":"https://shop.example.com/#key=app_x"}`, "POST ws/apps/a2/links": `{"link":{"id":"l4","label":"Ana"},"path":"/apps/a2#key=app_y"}`, "DELETE " + links + "/l1": "204 "}
	srv := play(t, answers)
	s, _ := Load()
	if out, _, err := run(t, "app", "link", "prices"); err != nil || flat(out) != "ID FOR LAST OPENED CREATED l1 Ana 2026-12-02 2026-12-01 l2 Office never 2026-12-01" {
		t.Errorf("list: %v\n%s", err, out)
	}
	if out, _, err := run(t, "app", "links", "ls", "orders"); err != nil || out != "\"Orders\" has no personal link. Make one with: capiflow app link create orders --for NAME\n" {
		t.Errorf("none: %v %q", err, out)
	}
	if out, _, err := run(t, "app", "link", "orders", "-o", "json"); err != nil || out != "[]\n" {
		t.Errorf("none, for programs: %v %q", err, out)
	}
	checkChanges(t, srv, "app link", []change{{"create prices --for Ana", "POST " + links, map[string]any{"label": "Ana"}, "Link for Ana (not shown again):\nhttps://shop.example.com/#key=app_x\n"}})
	out, errOut, err := run(t, "app", "link", "create", "orders", "--for", "Ana")
	if err != nil || out != "Link for Ana (not shown again):\n"+s.Server+"/apps/a2#key=app_y\n" || !strings.Contains(errOut, `Note: "Orders" is internal, and a link opens only a restricted app: capiflow app access orders restricted`) {
		t.Errorf("a link that opens nothing yet: %v\n%s\n%s", err, out, errOut)
	}
	if out, _, err := run(t, "app", "link", "delete", "prices", "l1"); err != nil || out != "Link taken back.\n" {
		t.Errorf("delete: %v %q", err, out)
	}
	checkRefusals(t, "app link", map[string]string{"create prices": `required flag(s) "for" not set`})
	checkBroken(t, answers, "app link", map[string]string{"prices": "GET " + links, "create prices --for Ana": "POST " + links, "delete prices l1": "DELETE " + links + "/l1"})
}

func TestAppVersions(t *testing.T) {
	const versions = "GET ws/apps/a1/versions"
	answers := map[string]string{"GET ws/apps": twoApps, "POST ws/apps/a1/versions/2/restore": pricesApp + "}",
		versions: `[{"number":3,"actorName":"Ana","source":"assistant","updatedAt":"2026-12-02T12:00:00Z","current":true,"changes":{"added":["One"],"changed":["A","B","C","D"],"look":true}},{"number":2,"source":"cli","updatedAt":"2026-12-02T12:00:00Z","restoredFrom":1},{"number":1,"updatedAt":"2026-12-01T12:00:00Z","changes":{"details":true}}]`}
	srv := play(t, answers)
	if out, _, err := run(t, "app", "versions", "prices"); err != nil || flat(out) != "VERSION CHANGED BY FROM WHAT CURRENT 3 2026-12-02 Ana assistant new: One; changed: A, B, 2 more; theme * 2 2026-12-02 - capiflow back to version 1 1 2026-12-01 - - -" {
		t.Errorf("list: %v\n%s", err, out)
	}
	checkChanges(t, srv, "app", []change{{"restore prices 2", "POST ws/apps/a1/versions/2/restore", map[string]any{}, "The app \"Prices\" is again what it was in version 2.\n"}})
	checkRefusals(t, "app", map[string]string{"restore prices last": `"last" is not the number of a version (capiflow app versions prices lists them)`, "restore prices 0": `"0" is not the number of a version`})
	checkBroken(t, answers, "app", map[string]string{"versions prices": versions, "restore prices 2": "POST ws/apps/a1/versions/2/restore"})
}

func TestPictures(t *testing.T) {
	answers := map[string]string{"GET ws/media": `[{"id":"m1","name":"logo.png","type":"image/png","size":1536,"url":"/api/v1/media/m1","createdAt":"2026-12-01T12:00:00Z"}]`,
		"POST ws/media": `{"id":"m2","name":"banner.jpg","url":"/api/v1/media/m2"}`, "DELETE ws/media/m1": "204 "}
	srv := play(t, answers)
	if out, _, err := run(t, "app", "media"); err != nil || flat(out) != "NAME TYPE SIZE ADDRESS ID UPLOADED logo.png image/png 1.5 KB /api/v1/media/m1 m1 2026-12-01" {
		t.Errorf("list: %v\n%s", err, out)
	}
	file := inFolder(t, map[string]string{"banner.jpg": "a picture"}) + "/banner.jpg"
	if out, _, err := run(t, "app", "media", "upload", file, file); err != nil || out != strings.Repeat("banner.jpg uploaded: /api/v1/media/m2\n", 2) {
		t.Errorf("upload: %v %q", err, out)
	}
	srv.mu.Lock()
	if last := srv.asked[len(srv.asked)-1]; !strings.Contains(last.body, `name="file"; filename="banner.jpg"`) || !strings.Contains(last.body, "a picture") {
		t.Errorf("it sent %q", last.body)
	}
	srv.mu.Unlock()
	for _, ref := range []string{"logo.png", "m1"} {
		if out, _, err := run(t, "app", "pictures", "delete", ref, "--yes"); err != nil || out != "Deleted picture \"logo.png\".\n" {
			t.Errorf("delete %s: %v %q", ref, err, out)
		}
	}
	noTerminal(t)
	checkRefusals(t, "app media", map[string]string{"upload nowhere.png": "nowhere.png: ", "upload " + filepath.Dir(file): filepath.Dir(file) + ": ", "delete nope.png": `no picture named "nope.png" (capiflow app media lists them)`, "delete logo.png": "add --yes to delete without a terminal to confirm on"})
	checkBroken(t, answers, "app media", map[string]string{"": "GET ws/media", "upload " + file: "POST ws/media", "delete m1": "GET ws/media", "delete m1 --yes": "DELETE ws/media/m1"})
}
