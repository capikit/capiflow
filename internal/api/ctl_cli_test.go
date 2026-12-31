package api

import (
	"github.com/spf13/cobra"

	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/auth"
	"github.com/capikit/capiflow/internal/agent"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/ctl"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/engine"
	"github.com/capikit/capiflow/internal/eventbus"
	"github.com/capikit/capiflow/internal/media"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/nodes/core"
	"github.com/capikit/capiflow/internal/nodes/native"
	"github.com/capikit/capiflow/internal/providers"
	"github.com/capikit/capiflow/internal/room"
	"github.com/capikit/capiflow/internal/scheduler"
	"github.com/capikit/capiflow/internal/script"
	"github.com/capikit/capiflow/internal/serverbox"
	"github.com/capikit/capiflow/internal/sites"
	"github.com/capikit/capiflow/internal/store"
	"github.com/capikit/capiflow/internal/userdata"
)

// ctlFixture is a server for `capiflow ctl` tests.
type ctlFixture struct {
	st     *store.Store
	ws     string
	server string
	api    *Server
	admin  domain.User
}

// ctlServer runs the whole API (authentication, roles, audit) on a fresh
// database, with an admin who owns a workspace, and points `capiflow ctl` at
// it with an API key of that admin.
func ctlServer(t *testing.T) *ctlFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, err := store.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	vault, err := crypto.NewVault([]byte("0123456789abcdef0123456789abcdef"), st)
	if err != nil {
		t.Fatal(err)
	}
	reg := nodes.NewRegistry()
	reg.Register(core.All()...)
	reg.Register(native.All()...)
	reg.RegisterCredential(native.Credentials()...)
	bus := eventbus.New()
	mgr := providers.NewManager(st, vault, llm.EnvConfig{})
	ud := userdata.New(t.TempDir())
	t.Cleanup(func() { ud.Close() })
	eng := engine.New(reg, script.New(2*time.Second), st, bus, vault, mgr, engine.Options{Workers: 1, Timeout: time.Minute, UserData: ud}, log)
	ag := agent.New(st, eng, mgr, bus, log)
	rooms := &room.Service{Store: st, Providers: mgr, Bus: bus, Log: log, Parallel: 2, Tasks: room.AgentTasks{Agent: ag, Store: st}}
	box := &serverbox.Box{Store: st, Vault: vault}
	eng.SetServerCapibox(box.Link)
	at := &sites.Sites{Store: st, Front: serverbox.Front{Box: box}, Log: log}
	box.Names = at
	s := New(Deps{Store: st, Engine: eng, Agent: ag, Rooms: rooms, LLM: mgr, Scheduler: scheduler.New(st, eng, log), Bus: bus, Vault: vault,
		Log: log, Sites: at, Box: box, UserData: ud, Media: &media.Library{Dir: t.TempDir(), Records: st}})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	admin := &domain.User{Email: "admin@example.com", Name: "Admin", IsAdmin: true}
	if err := st.CreateUser(ctx, admin); err != nil {
		t.Fatal(err)
	}
	ws, err := st.CreateWorkspace(ctx, "Main", admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	f := &ctlFixture{st: st, ws: ws.ID, server: srv.URL, api: s, admin: *admin}
	t.Setenv("CAPIFLOW_CTL_CONFIG", filepath.Join(t.TempDir(), "none.yaml"))
	t.Setenv("CAPIFLOW_SERVER", srv.URL)
	t.Setenv("CAPIFLOW_WORKSPACE", ws.ID)
	t.Setenv("CAPIFLOW_TOKEN", f.key(t, admin.ID, "laptop"))
	return f
}

// key mints an API key for a user, as the panel would.
func (f *ctlFixture) key(t *testing.T, userID, name string) string {
	t.Helper()
	token, hash, err := auth.NewToken("cfl_")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.CreateAPIKey(context.Background(), userID, name, token[:10], hash, []string{"api"}, false); err != nil {
		t.Fatal(err)
	}
	return token
}

// ctlCLI runs `capiflow ctl ARGS...` with stdin as standard input and returns
// what it printed on standard output and standard error.
func ctlCLI(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	rd, wr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	erd, ewr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	ird, iwr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { io.WriteString(iwr, stdin); iwr.Close() }()
	oldOut, oldErr, oldIn := os.Stdout, os.Stderr, os.Stdin
	os.Stdout, os.Stderr, os.Stdin = wr, ewr, ird
	done := make(chan string, 2)
	go func() { b, _ := io.ReadAll(rd); done <- string(b) }()
	go func() { b, _ := io.ReadAll(erd); done <- string(b) }()
	cmd := &cobra.Command{Use: "capiflow", SilenceUsage: true}
	cmd.AddGroup(ctl.HelpGroups()...)
	cmd.AddCommand(ctl.Commands(nil)...)
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	runErr := cmd.ExecuteContext(context.Background())
	wr.Close()
	ewr.Close()
	os.Stdout, os.Stderr, os.Stdin = oldOut, oldErr, oldIn
	ird.Close()
	out := <-done + <-done
	return out, runErr
}

func ctlOK(t *testing.T, args ...string) string {
	t.Helper()
	return ctlIn(t, "", args...)
}

func ctlIn(t *testing.T, stdin string, args ...string) string {
	t.Helper()
	out, err := ctlCLI(t, stdin, args...)
	if err != nil {
		t.Fatalf("capiflow ctl %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func ctlFails(t *testing.T, want string, args ...string) {
	t.Helper()
	out, err := ctlCLI(t, "", args...)
	if err == nil || !strings.Contains(err.Error()+out, want) {
		t.Fatalf("capiflow ctl %s: want an error with %q, got %v\n%s", strings.Join(args, " "), want, err, out)
	}
}

func has(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in:\n%s", w, out)
		}
	}
}

// What the panel does outside infrastructure can be done with `capiflow ctl`,
// through the same REST API, roles and audit log.
func TestCtlParity(t *testing.T) {
	f := ctlServer(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	has(t, ctlOK(t, "workspace"), "*", "Main")

	// Projects and folders.
	ctlOK(t, "workspace", "project", "create", "Billing", "--description", "money")
	ctlOK(t, "workspace", "project", "edit", "Billing", "--name", "Finance")
	has(t, ctlOK(t, "workspace", "project"), "Finance", "General")
	ctlOK(t, "workspace", "folder", "create", "Reports", "--project", "Finance")
	ctlOK(t, "workspace", "folder", "create", "Daily", "--parent", "Reports", "--project", "Finance")
	has(t, ctlOK(t, "workspace", "folder", "--project", "Finance"), "Reports/Daily")

	// Workflows: create in a folder, fill with apply, publish, activate.
	ctlOK(t, "workflow", "create", "Report", "--project", "Finance", "--folder", "Reports/Daily")
	has(t, ctlOK(t, "workspace", "project", "get", "Finance"), "Report", "Reports/Daily")
	ctlOK(t, "apply", "-f", write("wf.yaml", "workflow: Report\nproject: Finance\nsteps:\n  - name: Start\n    type: trigger.manual\n"))
	has(t, ctlOK(t, "workflow", "publish", "Report", "-m", "first", "--no-activate"), "version 1", "(inactive)")
	has(t, ctlOK(t, "workflow", "activate", "Report"), "is active")
	has(t, ctlOK(t, "workflow"), "Report", "active")
	has(t, ctlOK(t, "workflow", "deactivate", "Report"), "is inactive")
	has(t, ctlOK(t, "workflow", "versions", "Report"), "first", "*")
	has(t, ctlOK(t, "workflow", "restore", "Report", "1"), "version 1")
	ctlFails(t, "no version", "workflow", "restore", "Report", "9")
	ctlOK(t, "workflow", "edit", "Report", "--description", "the daily one")
	ctlOK(t, "workflow", "edit", "Report", "--name", "Daily report")
	ctlOK(t, "workflow", "move", "Daily report", "--root")
	ctlFails(t, "not empty", "workspace", "folder", "rm", "Reports", "--project", "Finance")
	ctlOK(t, "workspace", "folder", "edit", "Reports/Daily", "--name", "Everyday", "--project", "Finance")
	ctlOK(t, "workspace", "folder", "move", "Everyday", "--root", "--project", "Finance")
	has(t, ctlOK(t, "workspace", "folder", "--project", "Finance"), "Everyday", "Reports")
	ctlOK(t, "workspace", "folder", "rm", "Everyday", "--project", "Finance")
	ctlOK(t, "workflow", "move", "Daily report", "--project", "General")

	// Executions and the assistant's questions.
	ctlFails(t, "not found", "execution", "stop", "nope")
	has(t, ctlOK(t, "assistant", "interactions", "Daily report"), "waits for nothing")
	ctlFails(t, "nothing with this id waits for an answer", "assistant", "interactions", "approve", "nope")
	ctlFails(t, "--answer", "assistant", "interactions", "answer", "nope")
	ctlOK(t, "assistant", "Daily report")
	// "-" is the workspace assistant, the one opened from any other screen.
	ctlOK(t, "assistant", "-")
	has(t, ctlOK(t, "assistant", "interactions", "-"), "waits for nothing")
	ctlOK(t, "assistant", "clear", "-")
	ctlFails(t, "no workflow named", "assistant", "no such workflow")
	ctlFails(t, "no workflow named", "assistant", "ask", "no such workflow", "hi")
	ctlFails(t, "no workflow named", "assistant", "compact", "no such workflow")
	ctlFails(t, "", "assistant", "ask", "-", "hi", "--provider", "no such provider")
	ctlFails(t, "", "assistant", "compact", "-", "--provider", "no such provider")
	ctlOK(t, "assistant", "compact", "-")
	has(t, ctlOK(t, "assistant", "ask", "-", "hello", "--no-wait"), "Sent.")

	// Data tables.
	csv := write("quotes.csv", "coin,price\nUSD,5.4\nEUR,6.1\n")
	has(t, ctlOK(t, "table", "import", "quotes", csv, "--create"), "Imported 2", "New columns: coin (text), price (number)")
	ctlFails(t, "--column takes NAME:TYPE", "table", "import", "codes", csv, "--create", "--column", "price")
	ctlFails(t, "no column \"cost\"", "table", "import", "codes", csv, "--create", "--column", "cost:text")
	has(t, ctlOK(t, "table", "import", "codes", csv, "--create", "--column", "price:text"), "coin (text), price (text)")
	ctlOK(t, "table", "rm", "codes", "--yes")
	has(t, ctlOK(t, "table", "row", "create", "quotes", "--set", "coin=GBP", "--set", "price=7"), "Created 1")
	has(t, ctlIn(t, `[{"coin":"JPY"},{"coin":"CHF"}]`, "table", "row", "create", "quotes", "-f", "-"), "Created 2")
	has(t, ctlOK(t, "table", "row", "edit", "quotes", "1", "--set", "price=5.5"), "Updated row 1")
	ctlOK(t, "table", "row", "rm", "quotes", "4", "5")
	rows := ctlOK(t, "table", "row", "ls", "quotes", "--sort", "id")
	has(t, rows, "USD", "5.5", "GBP")
	if strings.Contains(rows, "JPY") {
		t.Fatalf("deleted rows listed:\n%s", rows)
	}
	has(t, ctlOK(t, "table", "row", "ls", "quotes", "--where", `[{"column":"coin","op":"eq","value":"EUR"}]`, "-o", "json"), `"coin": "EUR"`)
	ctlOK(t, "table", "edit", "quotes", "--rename", "price=bid", "--add", "note:text")
	has(t, ctlOK(t, "table", "get", "quotes"), "bid", "note")
	has(t, ctlOK(t, "table", "export", "quotes"), "id,coin", "USD")
	out := filepath.Join(dir, "out.csv")
	ctlOK(t, "table", "export", "quotes", "-o", out)
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "GBP") {
		t.Fatalf("export file: %s", b)
	}
	ctlFails(t, "--yes", "table", "rm", "quotes")
	ctlOK(t, "table", "rm", "quotes", "--yes")
	if strings.Contains(ctlOK(t, "table"), "quotes") {
		t.Fatal("dropped table still listed")
	}

	// Low-code apps.
	ctlOK(t, "apply", "-f", write("app.yaml", "app: Prices\nslug: prices\npages:\n  - title: Home\n    blocks: []\n"))
	has(t, ctlOK(t, "app"), "Prices", "prices", "/apps/")
	// An app goes by its name, its slug or its id, whatever is done with it.
	for _, ref := range []string{"prices", "Prices", " PRICES "} {
		has(t, ctlOK(t, "app", "export", ref), "app: Prices")
	}
	has(t, ctlOK(t, "export", "app", "Prices"), "app: Prices")
	has(t, ctlOK(t, "app", "access", "Prices", "restricted"), `The app "Prices" is now restricted`)
	has(t, ctlOK(t, "app", "link", "create", "Prices", "--for", "Ana"), "Link for Ana")
	links := ctlOK(t, "app", "link", "Prices")
	has(t, links, "Ana", "never")
	ctlOK(t, "app", "link", "delete", "Prices", strings.Fields(strings.Split(links, "\n")[1])[0])
	has(t, ctlOK(t, "app", "move", "Prices", "--project", "Finance"), `The app "Prices" is in the project Finance now.`)
	ctlOK(t, "apply", "-f", write("app2.yaml", "app: Prices\nslug: prices-2\npages:\n  - title: Home\n    blocks: []\n"))
	for _, args := range [][]string{{"get", "Prices"}, {"rm", "Prices", "--yes"}, {"access", "Prices", "public"}, {"link", "Prices"},
		{"link", "create", "Prices", "--for", "Ana"}, {"link", "delete", "Prices", "x"}, {"move", "Prices", "--no-project"}} {
		ctlFails(t, `2 apps are named "Prices"; use the id`, append([]string{"app"}, args...)...)
	}
	ctlOK(t, "app", "rm", "prices-2", "--yes")
	has(t, ctlOK(t, "app", "rm", "Prices", "--yes"), `Deleted app "Prices"`)
	ctlFails(t, `no app named "prices"`, "app", "get", "prices")

	// Connections: secrets come from a file or standard input, and are never
	// printed back.
	has(t, ctlOK(t, "connection", "types", "httpBasic"), "password", "user")
	secret := write("jira.yaml", "password: s3cr3t-from-file\n")
	created := ctlOK(t, "connection", "create", "Jira", "--type", "httpBasic", "--set", "user=bot", "-f", secret)
	has(t, created, `Created connection "Jira"`)
	ctlFails(t, "password", "connection", "create", "Half", "--type", "httpBasic", "--set", "user=x")
	got := ctlOK(t, "connection", "show", "Jira")
	has(t, got, "user:", "bot", "password:")
	if strings.Contains(got, "s3cr3t") {
		t.Fatalf("get printed a secret:\n%s", got)
	}
	edited := ctlIn(t, "s3cr3t-from-stdin\n", "connection", "edit", "Jira", "--set-stdin", "password", "--set", "user=bot2")
	if strings.Contains(edited, "s3cr3t") {
		t.Fatalf("edit printed a secret:\n%s", edited)
	}
	if warn := ctlOK(t, "connection", "edit", "Jira", "--set", "password=flag-secret"); !strings.Contains(warn, "shell's history") || strings.Contains(warn, "flag-secret") {
		t.Fatalf("a secret flag should warn and not echo:\n%s", warn)
	}
	has(t, ctlOK(t, "connection", "show", "Jira", "-o", "json"), `"user": "bot2"`)
	ctlFails(t, "has no field", "connection", "edit", "Jira", "--set", "nope=1")
	has(t, ctlOK(t, "connection"), "Jira", "httpBasic")
	ctlOK(t, "connection", "rm", "Jira", "--yes")

	// AI providers: the key comes from a file or standard input.
	has(t, ctlOK(t, "provider", "kinds"), "ollama", "openai_compat")
	ctlOK(t, "provider", "create", "Local", "--kind", "ollama", "--base-url", "http://127.0.0.1:9")
	ctlIn(t, "sk-test-key\n", "provider", "create", "Compat", "--kind", "openai_compat", "--base-url", "http://127.0.0.1:9/v1", "--key-stdin")
	ctlOK(t, "provider", "edit", "Local", "--model", "llama3.3")
	list := ctlOK(t, "provider")
	has(t, list, "Local", "llama3.3", "http://127.0.0.1:9", "Compat")
	if strings.Contains(list, "sk-test") {
		t.Fatalf("providers printed a key:\n%s", list)
	}
	ctlOK(t, "provider", "rm", "Compat", "--yes")
	ctlOK(t, "provider", "rm", "Local", "--yes")

	// Members, and roles enforced by the API for every key.
	viewer := &domain.User{Email: "ana@example.com", Name: "Ana"}
	if err := f.st.CreateUser(context.Background(), viewer); err != nil {
		t.Fatal(err)
	}
	ctlOK(t, "workspace", "member", "add", "ana@example.com", "--role", "viewer")
	has(t, ctlOK(t, "workspace", "member"), "ana@example.com", "viewer")
	admin := os.Getenv("CAPIFLOW_TOKEN")
	t.Setenv("CAPIFLOW_TOKEN", f.key(t, viewer.ID, "ana"))
	ctlFails(t, "not allowed", "workspace", "project", "create", "Nope")
	has(t, ctlOK(t, "workspace", "project"), "Finance")
	t.Setenv("CAPIFLOW_TOKEN", admin)
	ctlOK(t, "workspace", "member", "edit", "ana@example.com", "--role", "editor")
	has(t, ctlOK(t, "workspace", "member"), "editor")
	ctlOK(t, "workspace", "member", "rm", "Ana", "--yes")

	// Keys, modules, users, audit; minting keys and installing modules stay
	// with a person signed in to the panel.
	has(t, ctlOK(t, "key"), "laptop", "cfl_")
	ctlOK(t, "module")
	has(t, ctlOK(t, "admin", "user"), "admin@example.com", "ana@example.com")
	audit := ctlOK(t, "workspace", "audit", "--limit", "200")
	has(t, audit, "project.create", "folder.delete", "workflow.publish", "workflow.activate", "table.import", "credential.create", "member.add", "api-key")
	has(t, ctlOK(t, "workspace", "audit", "--action", "credential.", "-o", "csv"), "credential.delete")

	// Projects can be deleted, but not the last one.
	ctlOK(t, "workflow", "rm", "Daily report", "--yes")
	ctlOK(t, "workspace", "project", "rm", "Finance", "--yes")
	ctlFails(t, "at least one project", "workspace", "project", "rm", "General", "--yes")
}
