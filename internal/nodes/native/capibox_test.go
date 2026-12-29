package native

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/capibox/capiboxtest"
	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
)

// boxCtx runs a step that asks a capibox, a git host or what applies files.
// It keeps what the step says and what it leaves in the activity.
type boxCtx struct {
	*fakeCtx
	box     *capibox.Client
	named   []string // the connections asked for by name
	cred    map[string]any
	files   nodes.Files
	check   bool
	said    []string
	audited []string
}

func (c *boxCtx) Capibox(name string) (*capibox.Client, error) {
	c.named = append(c.named, name)
	if c.box == nil {
		return nil, errors.New("this workspace has no connection to a capibox")
	}
	return c.box, nil
}
func (c *boxCtx) Credential() (string, map[string]any, error) { return "httpBearer", c.cred, nil }
func (c *boxCtx) Files() (nodes.Files, error) {
	if c.files == nil {
		return nil, errors.New("files cannot be applied on this server")
	}
	return c.files, nil
}
func (c *boxCtx) Check() bool               { return c.check }
func (c *boxCtx) Log(f string, args ...any) { c.said = append(c.said, fmt.Sprintf(f, args...)) }
func (c *boxCtx) Audit(action, name string, _ map[string]any) {
	c.audited = append(c.audited, action+" "+name)
}

func (c *boxCtx) told() string { return strings.Join(c.said, "\n") }

// step is one of the steps of this file, with a capibox that answers as told.
func step(t *testing.T, typ string, params map[string]any, items ...domain.Item) (nodes.Node, *boxCtx, *capiboxtest.Server) {
	t.Helper()
	at := slices.IndexFunc(capiboxSteps(), func(n nodes.Node) bool { return n.Descriptor().Type == typ })
	if at < 0 {
		t.Fatalf("there is no step %s", typ)
	}
	n := capiboxSteps()[at]
	if len(items) == 0 {
		items = []domain.Item{{}}
	}
	srv := capiboxtest.New(t)
	return n, &boxCtx{fakeCtx: &fakeCtx{desc: n.Descriptor(), params: params, in: items}, box: srv.Client(t)}, srv
}

func fails(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: %v, want %q", what, err, want)
	}
}

// archive is a repository as git hosts send it: a .tar.gz with one folder at
// the top.
func archive(t *testing.T, files map[string]string, more ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(h tar.Header, body string) {
		h.Size = int64(len(body))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		io.WriteString(tw, body)
	}
	add(tar.Header{Name: "shop-abc/", Typeflag: tar.TypeDir, Mode: 0o755}, "")
	for name, text := range files {
		add(tar.Header{Name: "shop-abc/" + name, Typeflag: tar.TypeReg, Mode: 0o644}, text)
	}
	for _, h := range more {
		h.Name = "shop-abc/" + h.Name
		add(h, "")
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// gitHost serves one repository, ana/shop, and notes what it was asked.
func gitHost(t *testing.T, body []byte) (address string, asked *[]string) {
	asked = &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.Path+" "+r.Header.Get("Authorization"))
		if !strings.HasPrefix(r.URL.Path, "/api/v1/repos/ana/shop/archive/") {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/ana/shop", asked
}

func TestHowEachGitHostIsAsked(t *testing.T) {
	for _, c := range []struct{ provider, repo, ref, want, header, value string }{
		{"auto", "https://github.com/ana/shop.git", "abc", "https://api.github.com/repos/ana/shop/tarball/abc", "Authorization", "Bearer tk"},
		{"github", "https://git.example.com/ana/shop", "main", "https://git.example.com/api/v3/repos/ana/shop/tarball/main", "Authorization", "Bearer tk"},
		{"auto", "https://gitlab.com/team/sub/site", "v1", "https://gitlab.com/api/v4/projects/team%2Fsub%2Fsite/repository/archive.tar.gz?sha=v1", "PRIVATE-TOKEN", "tk"},
		{"gitea", "https://git.example.com/lia/api.git", "dev", "https://git.example.com/api/v1/repos/lia/api/archive/dev.tar.gz", "Authorization", "token tk"},
		{"auto", "https://codeberg.org/lia/api/", "feat/x", "https://codeberg.org/api/v1/repos/lia/api/archive/feat%2Fx.tar.gz", "Authorization", "token tk"},
	} {
		req, err := repository{address: c.repo, ref: c.ref, provider: c.provider, token: "tk"}.request()
		if err != nil || req.URL.String() != c.want || req.Header.Get(c.header) != c.value {
			t.Errorf("%s %s: %v %v", c.provider, c.repo, req, err)
		}
	}
	for want, bad := range map[string]repository{
		"is an https:// address":     {address: "git@github.com:ana/shop.git", ref: "main"},
		"address, like":              {address: "file:///etc", ref: "x"},
		"choose the git host":        {address: "https://git.example.com/a/b", ref: "main", provider: "auto"},
		"needs the owner":            {address: "https://github.com/shop", ref: "main"},
		"set the commit":             {address: "https://github.com/ana/shop"},
		"unknown git host: sourceit": {address: "https://git.example.com/a/b", ref: "main", provider: "sourceit"},
	} {
		if _, err := bad.request(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// Get the code takes a repository, as it is at a commit, to a volume of the
// capibox.
func TestGetTheCode(t *testing.T) {
	body := archive(t, map[string]string{"Dockerfile": "FROM alpine:3"})
	host, asked := gitHost(t, body)
	n, c, srv := step(t, "git.fetch", map[string]any{"volume": " Shop-Src ", "provider": "gitea", "capibox": " Office "}, domain.Item{"url": host, "commit": "abc"})
	c.cred = map[string]any{"token": "tk"}
	srv.Answer("GET /infra/volume/shop-src", map[string]any{"kind": "volume", "name": "shop-src"})
	srv.Answer("PUT /volumes/shop-src/files/archive?path=src&strip=1", map[string]any{"files": 1, "bytes": 13})
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	if it := res["main"][0]; it["repository"] != host || it["ref"] != "abc" || it["volume"] != "shop-src" || it["folder"] != "src" || it["files"] != 1 || it["bytes"] != int64(13) {
		t.Errorf("passed on %v", it)
	}
	all := srv.Asked()
	if last := all[len(all)-1]; last.Body != string(body) {
		t.Error("the capibox did not get the files as the git host sent them")
	}
	if !slices.Equal(*asked, []string{"/api/v1/repos/ana/shop/archive/abc.tar.gz token tk"}) || !slices.Equal(c.named, []string{"Office"}) || !slices.Equal(c.audited, []string{"git.fetch " + host}) {
		t.Errorf("asked %v, of the capibox %v, activity %v", *asked, c.named, c.audited)
	}

	// A check asks nobody, and says what would be fetched.
	c.check, *asked = true, nil
	before := len(srv.Asked())
	if res, err := n.Execute(c); err != nil || res["main"][0]["action"] != "fetch" || len(*asked) != 0 || len(srv.Asked()) != before {
		t.Errorf("a check: %v %v, asked %v", res, err, *asked)
	}
	c.check = false
	for want, change := range map[string]map[string]any{
		"set the volume":                       {"volume": " "},
		"was not found; a private repository":  {"repository": strings.Replace(host, "/ana/", "/lia/", 1)},
		"set the commit, branch or tag to get": {"ref": ""},
	} {
		n, bad, _ := step(t, "git.fetch", map[string]any{"volume": "v", "provider": "gitea"}, domain.Item{"url": host, "commit": "abc"})
		for k, v := range change {
			bad.params[k] = v
		}
		_, err := n.Execute(bad)
		fails(t, want, err, want)
	}
	c.box, *asked = nil, nil
	_, err = n.Execute(c)
	fails(t, "a workspace without a capibox", err, "no connection to a capibox")
	if len(*asked) != 0 {
		t.Error("the code was downloaded with nowhere to put it")
	}
}

func TestWhatTheGitHostRefuses(t *testing.T) {
	for status, want := range map[int]string{401: "choose a connection with a token", 403: "choose a connection with a token", 404: "a private repository answers this way without a token", 502: "the git host answered 502"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
		_, err := repository{address: srv.URL + "/ana/shop", ref: "main", provider: "gitea"}.open(t.Context())
		fails(t, fmt.Sprint(status), err, want)
		srv.Close()
		_, err = repository{address: srv.URL + "/ana/shop", ref: "main", provider: "gitea"}.open(t.Context())
		fails(t, "a host that is gone", err, "could not reach the git host")
	}
}

// Of a repository the YAML files directly in a folder are read, in the order
// of their names, or one file.
func TestWhichFilesAreRead(t *testing.T) {
	repo := archive(t, map[string]string{
		"deploy/shop.yaml": "kind: container", "deploy/a.YML": "kind: volume", "deploy/.hidden.yaml": "x", "deploy/readme.md": "x",
		"deploy/more/other.yaml": "x", "app.yaml": "x", "top.yml": "x", "empty/readme.md": "x",
	}, tar.Header{Name: "deploy/dir.yaml/", Typeflag: tar.TypeDir, Mode: 0o755}, tar.Header{Name: "links/x.yaml", Typeflag: tar.TypeSymlink, Linkname: "../../secret.yaml"})
	for folder, want := range map[string][]string{
		"deploy": {"deploy/a.YML", "deploy/shop.yaml"}, " /deploy/ ": {"deploy/a.YML", "deploy/shop.yaml"},
		"deploy/shop.yaml": {"deploy/shop.yaml"}, "deploy/more": {"deploy/more/other.yaml"}, "": {"app.yaml", "top.yml"}, ".": {"app.yaml", "top.yml"},
	} {
		files, err := yamlFiles(bytes.NewReader(repo), folder)
		var got []string
		for _, f := range files {
			got = append(got, f.Name)
		}
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %v %v", folder, got, err)
		}
	}
	if files, _ := yamlFiles(bytes.NewReader(repo), "deploy/shop.yaml"); string(files[0].Data) != "kind: container" {
		t.Errorf("read %q", files[0].Data)
	}

	many, heavy := map[string]string{}, map[string]string{"big/x.yaml": strings.Repeat("#", applyMaxFile+1)}
	for i := range applyMaxFiles + 1 {
		many[fmt.Sprintf("many/%03d.yaml", i)] = "a: 1"
	}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		heavy["heavy/"+name+".yaml"] = strings.Repeat("#", applyMaxFile)
	}
	for _, c := range []struct {
		folder, want string
		repo         []byte
	}{
		{"../x", "write it without ..", repo},
		{"deploy/../../x", "write it without ..", repo},
		{"gone", `there is no .yaml or .yml file in the folder "gone" of the repository`, repo},
		{"empty", `there is no .yaml or .yml file in the folder "empty" of the repository`, repo},
		{"", "there is no .yaml or .yml file at the top of the repository", archive(t, map[string]string{"readme.md": "x"})},
		{"deploy/gone.yaml", "the repository has no file deploy/gone.yaml", repo},
		{"links", "links/x.yaml: it is a link", repo},
		{"links/x.yaml", "links are not followed", repo},
		{"many", `"many" has more than 200 YAML files`, archive(t, many)},
		{"heavy", `the YAML files of "heavy" are larger than 4 MB together`, archive(t, heavy)},
		{"big", "big/x.yaml: it is larger than 1 MB", archive(t, heavy)},
		{"deploy", "did not answer with the repository's files", []byte("<html>sign in</html>")},
		{"deploy", "the repository's files cannot be read", repo[:len(repo)/2]},
	} {
		_, err := yamlFiles(bytes.NewReader(c.repo), c.folder)
		fails(t, c.folder, err, c.want)
	}
	if _, err := yamlFiles(bytes.NewReader(repo), "gone"); !errors.Is(err, errNoFiles) {
		t.Errorf("nothing there is not told apart: %v", err)
	}
	r := &atMost{r: strings.NewReader("12345"), left: 3}
	if b, err := io.ReadAll(r); string(b) != "123" || err == nil {
		t.Errorf("more than may be read: %q %v", b, err)
	}
}

// fakeFiles stands for what applies files: it hands to the capibox the
// documents with kind:, and answers for the others.
type fakeFiles struct {
	done  []nodes.Applied
	err   error
	given [][]nodes.File
	opts  []nodes.FilesOpts
	there bool // hand the files to the capibox
}

func (f *fakeFiles) Apply(ctx context.Context, files []nodes.File, opt nodes.FilesOpts) ([]nodes.Applied, error) {
	f.given, f.opts = append(f.given, files), append(f.opts, opt)
	if f.there {
		return opt.Capibox(ctx, files, opt.DryRun)
	}
	return f.done, f.err
}

func (f *fakeFiles) names() []string {
	var out []string
	for _, files := range f.given {
		for _, x := range files {
			out = append(out, x.Name)
		}
	}
	return out
}

// applying is the step with a repository that has files.
func applying(t *testing.T, params map[string]any, files map[string]string, items ...domain.Item) (nodes.Node, *boxCtx, *capiboxtest.Server, *fakeFiles) {
	t.Helper()
	host, _ := gitHost(t, archive(t, files))
	params["repository"], params["ref"], params["provider"] = host, "main", "gitea"
	n, c, srv := step(t, nodes.ApplyFiles, params, items...)
	f := &fakeFiles{done: []nodes.Applied{{File: "deploy/shop.yaml", Kind: "table", Name: "orders", Action: "unchanged"}}}
	c.files = f
	return n, c, srv, f
}

// The step passes on one item for each thing the files describe, and says what
// changed, or that nothing did.
func TestApplyFilesSaysWhatItDid(t *testing.T) {
	one := map[string]string{"deploy/shop.yaml": "x"}
	n, c, _, f := applying(t, map[string]any{}, one)
	many := make([]changes.Change, maxChangeLines+3)
	for i := range many {
		many[i] = changes.Change{Field: fmt.Sprintf("columns.c%d", i), After: "v"}
	}
	f.done = []nodes.Applied{
		{File: "deploy/shop.yaml", Kind: "app", Name: "Shop", Action: "updated", Changes: []changes.Change{{Field: "access", Before: "internal", After: "public"}}},
		{File: "deploy/shop.yaml", Kind: "table", Name: "orders", Action: "unchanged"},
		{File: "deploy/tell.yaml", Kind: "workflow", Name: "Tell", Action: "created", Version: 1, Notes: []string{"warning: line 3: unknown setting"}},
		{File: "deploy/wide.yaml", Kind: "table", Name: "wide", Action: "updated", Changes: many},
	}
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	items := res["main"]
	if it := items[0]; it["kind"] != "app" || it["name"] != "Shop" || it["action"] != "updated" || it["changed"] != true || it["file"] != "deploy/shop.yaml" ||
		it["detail"] != `~ access: "internal" -> "public"` || it["state"] != nil || it["dryRun"] != nil {
		t.Errorf("the app: %v", it)
	}
	if it := items[1]; it["action"] != "unchanged" || it["changed"] != false || len(it) != 5 {
		t.Errorf("the table: %v", it)
	}
	if it := items[2]; it["version"] != 1 || it["note"] != "warning: line 3: unknown setting" {
		t.Errorf("the workflow: %v", it)
	}
	if d, _ := items[3]["detail"].(string); strings.Count(d, "\n") != maxChangeLines || !strings.HasSuffix(d, "… and 3 more") {
		t.Errorf("a long change: %q", d)
	}
	for _, want := range []string{"app/Shop updated (deploy/shop.yaml)\n~ access", "workflow/Tell created (deploy/tell.yaml)", "deploy/tell.yaml: warning: line 3"} {
		if !strings.Contains(c.told(), want) {
			t.Errorf("it did not say %q:\n%s", want, c.told())
		}
	}
	if strings.Contains(c.told(), "table/orders") || strings.Contains(c.told(), "Nothing to change") || f.opts[0].DryRun {
		t.Errorf("it said:\n%s", c.told())
	}

	n, c, _, _ = applying(t, map[string]any{}, one)
	if _, err := n.Execute(c); err != nil || c.told() != "Nothing to change: everything is already as the files say (1 in 1)" {
		t.Errorf("nothing changed, and it said %q %v", c.told(), err)
	}

	// A check, or being asked only to say, changes nothing.
	for _, way := range []string{"check", "dryRun"} {
		n, c, srv, f := applying(t, map[string]any{"dryRun": way == "dryRun"}, one)
		c.check = way == "check"
		f.done = []nodes.Applied{{File: "deploy/shop.yaml", Kind: "container", Name: "shop", Action: "created"}}
		res, err := n.Execute(c)
		if err != nil || !f.opts[0].DryRun || res["main"][0]["dryRun"] != true || len(srv.Asked()) != 0 || c.told() != "container/shop would be created (deploy/shop.yaml)" {
			t.Errorf("%s: %v %v, said %q, asked %v", way, res, err, c.told(), srv.Names())
		}
	}

	// A refused file fails the step; what was applied before it is in the log.
	n, c, _, f = applying(t, map[string]any{}, one)
	f.done = []nodes.Applied{{File: "a.yaml", Kind: "table", Name: "data", Action: "created"}, {File: "a.yaml", Kind: "table", Name: "old", Action: "unchanged"}}
	f.err = errors.New("shop.yaml, document 2: set the image")
	if _, err := n.Execute(c); !errors.Is(err, f.err) || c.told() != "table/data created (a.yaml)" {
		t.Errorf("refused: %v, said %q", err, c.told())
	}
	n, c, _, _ = applying(t, map[string]any{"folder": "gone"}, one)
	_, err = n.Execute(c)
	fails(t, "a folder that is not there", err, "gone")
	c.files = nil
	_, err = n.Execute(c)
	fails(t, "a server that applies no files", err, "cannot be applied on this server")

	// Items that ask for the same files get them once.
	n, c, _, f = applying(t, map[string]any{"folder": "{{ $json.at }}"}, map[string]string{"a/x.yaml": "x", "b/y.yaml": "x"}, domain.Item{"at": "a"}, domain.Item{"at": "a"}, domain.Item{"at": "b"})
	if _, err := n.Execute(c); err != nil || !slices.Equal(f.names(), []string{"a/x.yaml", "b/y.yaml"}) {
		t.Errorf("applied %v %v", f.names(), err)
	}
}

// The documents of a capibox go to it together, with the secrets the step
// names; what it answers names the files.
func TestApplyFilesInTheCapibox(t *testing.T) {
	two := map[string]string{"deploy/a.yaml": "kind: volume\nname: data", "deploy/shop.yaml": "kind: container\nname: Shop\nimage: nginx:1"}
	n, c, srv, f := applying(t, map[string]any{"secrets": "Shop-DB, mail\tkeys", "wait": false, "capibox": "Office"}, two)
	f.there = true
	srv.Answer("POST /infra/apply", map[string]any{"results": []map[string]any{{"kind": "volume", "name": "data", "action": "unchanged"},
		{"kind": "container", "name": "shop", "action": "updated", "message": "it restarts", "changes": []map[string]any{{"field": "copies", "before": 1, "after": 2}}}}})
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	asked := srv.Asked()
	want := `{"dryRun":false,"secrets":["shop-db","mail","keys"],"yaml":"---\nkind: volume\nname: data\n---\nkind: container\nname: Shop\nimage: nginx:1\n"}`
	if len(asked) != 1 || asked[0].Body != want || !slices.Equal(c.named, []string{"Office"}) {
		t.Errorf("asked %v of %v", asked, c.named)
	}
	items := res["main"]
	if items[0]["file"] != "deploy/a.yaml" || items[1]["file"] != "deploy/shop.yaml" || items[1]["note"] != "it restarts" || items[1]["detail"] != "~ copies: 1 -> 2" {
		t.Errorf("passed on %v", items)
	}
	if !slices.Equal(c.audited, []string{"capibox.container.updated shop"}) {
		t.Errorf("the activity: %v", c.audited)
	}

	// What it refuses names the file, and what was done before is told.
	srv.Answer("POST /infra/apply", capiboxtest.Refusal{Status: 400, Code: "invalid", Message: "image: no such image", Resource: "container/shop",
		Done: []map[string]any{{"kind": "volume", "name": "data", "action": "created"}}})
	_, err = n.Execute(c)
	fails(t, "refused", err, "deploy/shop.yaml: container/shop: image: no such image")
	if !strings.Contains(c.told(), "volume/data created (deploy/a.yaml)") {
		t.Errorf("it said %s", c.told())
	}
	n, c, _, f = applying(t, map[string]any{}, map[string]string{"deploy/a.yaml": "kind: volume\nname: ["})
	f.there = true
	_, err = n.Execute(c)
	fails(t, "a file that is no YAML", err, "deploy/a.yaml: not valid YAML")
	n, c, _, f = applying(t, map[string]any{}, two)
	f.there, c.box = true, nil
	_, err = n.Execute(c)
	fails(t, "no capibox", err, "deploy/a.yaml is for a capibox: this workspace has no connection")
}

// The step waits for the containers that changed, and says how each is. One
// whose image was never built is not waited for: the next step builds it.
func TestApplyFilesWaits(t *testing.T) {
	one := map[string]string{"deploy/shop.yaml": "kind: container\nname: shop"}
	container := func(name, image string) map[string]any {
		return map[string]any{"kind": "container", "name": name, "image": image, "status": map[string]any{"state": "ready", "summary": "1/1 ready"}}
	}
	start := func() (nodes.Node, *boxCtx, *capiboxtest.Server) {
		n, c, srv, f := applying(t, map[string]any{}, one)
		f.there = true
		srv.Answer("POST /infra/apply", map[string]any{"results": []map[string]any{{"kind": "container", "name": "shop", "action": "updated"},
			{"kind": "container", "name": "site", "action": "unchanged"}, {"kind": "container", "name": "new", "action": "created"}, {"kind": "domain", "name": "shop.example.com", "action": "created"}}})
		srv.Answer("GET /infra/container/shop", container("shop", "local/shop:latest"))
		srv.Answer("GET /infra/container/site", container("site", "nginx:1"))
		srv.Answer("GET /infra/container/new", container("new", "local/new"))
		srv.Answer("GET /infra/build/shop", map[string]any{"kind": "build", "name": "shop", "status": map[string]any{"state": "ready"}})
		srv.Answer("GET /infra/build/new", map[string]any{"kind": "build", "name": "new", "status": map[string]any{"state": "idle"}})
		srv.Answer("POST /infra/container/shop/actions/wait", map[string]any{"works": true, "state": "ready", "summary": "2/2 ready"})
		return n, c, srv
	}
	waits := func(srv *capiboxtest.Server) (out []string) {
		for _, a := range srv.Names() {
			if strings.HasSuffix(a, "/wait") {
				out = append(out, a)
			}
		}
		return out
	}
	n, c, srv := start()
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	items := res["main"]
	if !slices.Equal(waits(srv), []string{"POST /infra/container/shop/actions/wait"}) || items[0]["summary"] != "2/2 ready" || items[1]["summary"] != "1/1 ready" || items[3]["state"] != nil {
		t.Errorf("waited for %v, passed on %v", waits(srv), items)
	}
	if note, _ := items[2]["note"].(string); items[2]["state"] != nil || !strings.Contains(note, "it starts once its image is built (Build image, new)") {
		t.Errorf("one whose image is not built: %v", items[2])
	}

	// A refused version fails the step, with the file it comes from and, when
	// it ran an image built before, what solves it.
	const hint = "Put the step Build image before this one"
	bad := map[string]any{"works": false, "state": "failed", "problem": "version 2 was refused: it ended with code 1"}
	n, c, srv = start()
	srv.Answer("POST /infra/container/shop/actions/wait", bad)
	_, err = n.Execute(c)
	fails(t, "a refused version", err, "deploy/shop.yaml: version 2 was refused: it ended with code 1")
	fails(t, "what solves it", err, hint)
	srv.Answer("GET /infra/container/shop", container("shop", "nginx:9"))
	if _, err = n.Execute(c); err == nil || strings.Contains(err.Error(), hint) {
		t.Errorf("an image from elsewhere: %v", err)
	}
	srv.Answer("POST /infra/container/shop/actions/wait", capiboxtest.Refusal{Status: 503, Code: "unavailable", Message: "restarting"})
	_, err = n.Execute(c)
	fails(t, "a capibox that restarts meanwhile", err, "restarting")
	srv.Answer("GET /infra/container/shop", capiboxtest.Refusal{Status: 404, Code: "not_found", Message: "x"})
	_, err = n.Execute(c)
	fails(t, "a container that went away", err, `no container called "shop"`)
}

func TestRunAContainerOnce(t *testing.T) {
	n, c, srv := step(t, "capibox.run", map[string]any{"image": " alpine:3 ", "command": `sh -c "wc -l /data/list.txt"`, "stdin": "{{ $json.text }}", "network": "none", "workDir": "/data",
		"env":     []any{map[string]any{"name": "LANG", "value": "C"}},
		"volumes": []any{map[string]any{"source": "lists", "target": "/data", "readOnly": true}, map[string]any{}, map[string]any{"source": "out", "target": "/out"}}, "timeout": 60}, domain.Item{"text": "hello"})
	srv.Answer("POST /run", `{"message":"pulling alpine:3"}`+"\n"+`{"stream":"stdout","text":"3 list\n"}`+"\n"+`{"stream":"stderr","text":"careful\n"}`+"\n"+`{"exitCode":0}`)
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	if it := res["main"][0]; it["exitCode"] != 0 || it["stdout"] != "3 list\n" || it["stderr"] != "careful\n" || c.told() != "pulling alpine:3" || !slices.Equal(c.audited, []string{"capibox.run alpine:3"}) {
		t.Errorf("passed on %v, said %q, activity %v", it, c.told(), c.audited)
	}
	want := `{"command":["sh","-c","wc -l /data/list.txt"],"cpus":1,"env":{"LANG":"C"},"image":"alpine:3","memoryMb":512,"network":"none","stdin":"hello","timeoutSec":60,"volumes":["lists:/data:ro","out:/out"],"workDir":"/data"}`
	if body := srv.Asked()[0].Body; body != want {
		t.Errorf("asked\n%s\nwant\n%s", body, want)
	}

	srv.Answer("POST /run", `{"stream":"stderr","text":"no such file\n"}`+"\n"+`{"exitCode":2}`)
	_, err = n.Execute(c)
	fails(t, "a program that fails", err, "it ended with code 2: no such file")
	c.params["failOnError"] = false
	if res, err := n.Execute(c); err != nil || res["main"][0]["exitCode"] != 2 {
		t.Errorf("a failure that is passed on: %v %v", res, err)
	}
	srv.Answer("POST /run", `{"stream":"stderr","text":"half\n"}`+"\n"+`{"exitCode":-1,"error":"it passed its time limit of 1m0s"}`)
	_, err = n.Execute(c)
	fails(t, "out of time", err, "it passed its time limit of 1m0s\nhalf")

	c.check = true
	before := len(srv.Asked())
	if res, err := n.Execute(c); err != nil || res["main"][0]["action"] != "run" || len(srv.Asked()) != before {
		t.Errorf("a check: %v %v", res, err)
	}
	for want, change := range map[string][2]any{
		"set the image":            {"image", " "},
		"a volume needs its name":  {"volumes", []any{map[string]any{"source": "lists", "target": "data"}}},
		"a volume needs its name ": {"volumes", []any{map[string]any{"target": "/data"}}},
	} {
		n, bad, _ := step(t, "capibox.run", map[string]any{"image": "alpine:3", change[0].(string): change[1]})
		_, err := n.Execute(bad)
		fails(t, want, err, strings.TrimSpace(want))
	}
	c.box = nil
	_, err = n.Execute(c)
	fails(t, "no capibox", err, "no connection to a capibox")
}

func TestRunAJob(t *testing.T) {
	n, c, srv := step(t, "capibox.job", map[string]any{"job": " Report ", "env": []any{map[string]any{"name": "DAY", "value": "monday"}}})
	srv.Answer("GET /infra/job/report", map[string]any{"kind": "job", "name": "report"})
	srv.Answer("POST /infra/job/report/actions/run", map[string]any{"id": "r1", "status": "running", "attempt": 1, "attempts": 3})
	srv.Answer("POST /infra/job/report/actions/wait", map[string]any{"works": true, "run": map[string]any{"id": "r1", "status": "success", "output": "done", "attempt": 2, "attempts": 3}})
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	if it := res["main"][0]; it["job"] != "report" || it["run"] != "r1" || it["status"] != "success" || it["output"] != "done" || it["attempt"] != 2 || !slices.Equal(c.audited, []string{"capibox.job.run report"}) {
		t.Errorf("passed on %v, activity %v", it, c.audited)
	}
	asked := srv.Asked()
	if asked[0].Body != `{"args":{"env":{"DAY":"monday"}}}` || !strings.Contains(asked[1].Body, `"run":"r1"`) {
		t.Errorf("asked %v", asked)
	}
	srv.Answer("POST /infra/job/report/actions/wait", map[string]any{"works": false, "problem": "it ended with code 1", "run": map[string]any{"id": "r1", "status": "error", "exitCode": 1, "output": "a\nb"}})
	_, err = n.Execute(c)
	fails(t, "a job that fails", err, "job report failed: it ended with code 1\na\nb")
	c.params["failOnError"] = false
	if res, err := n.Execute(c); err != nil || res["main"][0]["status"] != "error" || res["main"][0]["exitCode"] != 1 {
		t.Errorf("a failure that is passed on: %v %v", res, err)
	}
	c.params["wait"] = false
	before := len(srv.Asked())
	if res, err := n.Execute(c); err != nil || res["main"][0]["status"] != "running" || len(srv.Asked()) != before+1 {
		t.Errorf("not waited for: %v %v", res, err)
	}
	c.check = true
	if res, err := n.Execute(c); err != nil || res["main"][0]["action"] != "run" {
		t.Errorf("a check: %v %v", res, err)
	}
	c.params["job"] = "ghost"
	_, err = n.Execute(c)
	fails(t, "a check of a job that is not there", err, `no job called "ghost"`)
	c.check = false
	_, err = n.Execute(c)
	fails(t, "a job that is not there", err, `no job called "ghost"`)
	c.params["job"] = ""
	_, err = n.Execute(c)
	fails(t, "no name", err, "set the name of the job")

	// A run that is stopped stops the job too.
	n, c, srv = step(t, "capibox.job", map[string]any{"job": "report"})
	ctx, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	c.ctx = ctx
	srv.Answer("POST /infra/job/report/actions/run", map[string]any{"id": "r2", "status": "running"})
	srv.Answer("POST /infra/job/report/actions/stop", map[string]any{})
	srv.Answer("POST /infra/job/report/actions/wait", func(_ http.ResponseWriter, r *http.Request) { <-ctx.Done() })
	if _, err := n.Execute(c); err == nil {
		t.Error("a run that was stopped went on")
	}
	asked = srv.Asked()
	if last := asked[len(asked)-1]; last.What != "POST /infra/job/report/actions/stop" || last.Body != `{"args":{"run":"r2"}}` {
		t.Errorf("the job was left running: %v", asked)
	}
}

func TestBuildAnImage(t *testing.T) {
	// Several items that ask for the same get it once.
	n, c, srv := step(t, "capibox.build", map[string]any{"build": "Shop", "noCache": true}, domain.Item{}, domain.Item{})
	srv.Answer("GET /infra/build/shop", map[string]any{"kind": "build", "name": "shop"})
	srv.Answer("POST /infra/build/shop/actions/run", map[string]any{})
	srv.Answer("POST /infra/build/shop/actions/wait", map[string]any{"works": true, "build": map[string]any{"image": "local/shop:latest", "status": "ready", "imageId": "abc", "cached": 1, "steps": 4, "output": "ok"}})
	res, err := n.Execute(c)
	if err != nil {
		t.Fatal(err)
	}
	if items := res["main"]; len(items) != 1 || items[0]["image"] != "local/shop:latest" || items[0]["status"] != "ready" || items[0]["steps"] != 4 || len(srv.Asked()) != 2 {
		t.Errorf("passed on %v, asked %v", items, srv.Names())
	}
	if srv.Asked()[0].Body != `{"args":{"noCache":true}}` || !slices.Equal(c.audited, []string{"capibox.build shop"}) {
		t.Errorf("asked %v, activity %v", srv.Asked(), c.audited)
	}
	srv.Answer("POST /infra/build/shop/actions/wait", map[string]any{"works": false, "problem": "RUN make ended with code 2", "build": map[string]any{"status": "failed", "output": "x\nno rule"}})
	_, err = n.Execute(c)
	fails(t, "a build that fails", err, "building shop failed: RUN make ended with code 2\nx\nno rule")
	c.params["failOnError"] = false
	if res, err := n.Execute(c); err != nil || res["main"][0]["status"] != "failed" {
		t.Errorf("a failure that is passed on: %v %v", res, err)
	}
	c.check = true
	if res, err := n.Execute(c); err != nil || res["main"][0]["action"] != "build" {
		t.Errorf("a check: %v %v", res, err)
	}
	c.params["build"] = "ghost"
	_, err = n.Execute(c)
	fails(t, "a check of a build that is not there", err, `no build called "ghost"`)
	c.params["build"] = " "
	_, err = n.Execute(c)
	fails(t, "no name", err, "set the name of the build")
}

func TestActOnTheCapibox(t *testing.T) {
	three := []domain.Item{{"n": "api"}, {"n": "api"}, {"n": "web"}}
	for _, a := range []struct {
		kind, action string
		times        int
	}{{"container", "restart", 1}, {"container", "stop", 1}, {"container", "rollback", 1}, {"container", "signal", 3}, {"job", "run", 3}} {
		n, c, srv := step(t, "capibox.action", map[string]any{"kind": a.kind, "name": "api", "action": a.action, "wait": false}, three...)
		srv.Answer("POST /infra/"+a.kind+"/api/actions/"+a.action, map[string]any{"revision": 2})
		res, err := n.Execute(c)
		if err != nil || len(srv.Asked()) != a.times || len(res["main"]) != a.times || res["main"][0]["revision"] != 2.0 {
			t.Errorf("%s %s: asked %v, passed on %v %v", a.kind, a.action, srv.Names(), res["main"], err)
		}
	}

	// After a restart it waits until the new copies work.
	n, c, srv := step(t, "capibox.action", map[string]any{"name": "{{ $json.n }}", "action": " Restart "}, three...)
	works := map[string]any{"works": true, "state": "ready", "summary": "1/1 ready"}
	for _, name := range []string{"api", "web"} {
		srv.Answer("POST /infra/container/"+name+"/actions/restart", map[string]any{})
		srv.Answer("POST /infra/container/"+name+"/actions/wait", works)
	}
	res, err := n.Execute(c)
	if err != nil || len(res["main"]) != 2 || res["main"][1]["summary"] != "1/1 ready" || len(srv.Asked()) != 4 || !slices.Equal(c.audited, []string{"capibox.container.restart api", "capibox.container.restart web"}) {
		t.Errorf("restarting two: %v %v, asked %v, activity %v", res, err, srv.Names(), c.audited)
	}
	srv.Answer("POST /infra/container/api/actions/wait", map[string]any{"works": false, "problem": "version 3 was refused: it ended with code 1"})
	_, err = n.Execute(c)
	fails(t, "a refused version", err, "version 3 was refused")

	// What only looks leaves nothing in the activity, and an answer that is a
	// list is passed on as one.
	n, c, srv = step(t, "capibox.action", map[string]any{"kind": "volume", "name": "site", "action": "files", "args": map[string]any{"path": "/"}})
	srv.Answer("GET /infra/volume/site", map[string]any{"kind": "volume", "name": "site"})
	srv.Answer("POST /infra/volume/site/actions/files", []any{"index.html"})
	res, err = n.Execute(c)
	if list, _ := res["main"][0]["result"].([]any); err != nil || len(list) != 1 || len(c.audited) != 0 || srv.Asked()[0].Body != `{"args":{"path":"/"}}` {
		t.Errorf("a list: %v %v, asked %v, activity %v", res, err, srv.Asked(), c.audited)
	}
	c.check = true
	if res, err := n.Execute(c); err != nil || res["main"][0]["changed"] != false || len(srv.Asked()) != 2 {
		t.Errorf("a check: %v %v, asked %v", res, err, srv.Names())
	}
	c.check = false
	for want, change := range map[string]map[string]any{
		`a step has no action "logs" of a volume: it has write, remove, files, read`: {"action": "logs"},
		`a step does nothing with a "network"`:                                       {"kind": "network"},
		"set the action":                                                             {"action": " "},
		"set the name":                                                               {"name": ""},
		"arguments are an object":                                                    {"args": []any{1}},
	} {
		n, bad, _ := step(t, "capibox.action", map[string]any{"kind": "volume", "name": "site", "action": "files"})
		for k, v := range change {
			bad.params[k] = v
		}
		_, err := n.Execute(bad)
		fails(t, want, err, want)
	}
	c.params["name"] = "ghost"
	_, err = n.Execute(c)
	fails(t, "one that is not there", err, `no volume called "ghost"`)
}
