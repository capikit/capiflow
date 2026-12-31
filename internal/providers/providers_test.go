package providers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
)

type storeOf []domain.LLMProvider

func (s storeOf) ListProviders(context.Context, string) ([]domain.LLMProvider, error) { return s, nil }

func (s storeOf) Provider(_ context.Context, _, id string) (domain.LLMProvider, error) {
	for _, p := range s {
		if p.ID == id {
			return p, nil
		}
	}
	return domain.LLMProvider{}, domain.ErrNotFound
}

// A provider of the database is built with its key opened, once it is used;
// a key of another workspace does not open.
func TestStoredKey(t *testing.T) {
	vault := crypto.TestVault()
	sealed, err := vault.Encrypt(t.Context(), "ws", []byte("made-up"))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(storeOf{{ID: "p1", Kind: "openai_compat", Name: "Ours", BaseURL: "http://localhost:1", APIKey: sealed, DefaultModel: "m1"}}, vault, llm.EnvConfig{})
	list, err := m.List(t.Context(), "ws")
	if err != nil || len(list) != 1 || list[0] != (llm.Info{ID: "p1", Kind: "openai_compat", Name: "Ours", DefaultModel: "m1"}) {
		t.Fatalf("%+v %v", list, err)
	}
	want := llm.Spec{Kind: "openai_compat", BaseURL: "http://localhost:1", APIKey: "made-up", Model: "m1"}
	if spec, err := m.Spec(t.Context(), "ws", "ours"); err != nil || spec != want {
		t.Fatalf("a spec that is not what was stored: %v", err)
	}
	if p, err := Build(want); err != nil || p.Kind() != "openai_compat" {
		t.Errorf("built in another process: %v", err)
	}
	if _, _, err := m.Get(t.Context(), "other", "p1"); err == nil || !strings.Contains(err.Error(), "decrypt provider key") {
		t.Errorf("the key of another workspace: %v", err)
	}
}

// A workspace without a provider is told where to add one.
func TestNoProvider(t *testing.T) {
	m := NewManager(storeOf{}, nil, llm.EnvConfig{})
	if _, _, err := m.Get(t.Context(), "ws", ""); !errors.Is(err, ErrNoProvider) || !strings.Contains(err.Error(), "Settings") {
		t.Fatal(err)
	}
	if _, _, err := m.Get(t.Context(), "ws", "gone"); !errors.Is(err, llm.ErrProviderNotFound) {
		t.Fatal(err)
	}
}

// How the command-line tools are started is written in testdata/cli-runs.txt:
// the arguments, the environment, the folders and the files. The sign-ins that
// servers have are in those folders, and the server's own settings
// (CAPIFLOW_MASTER_KEY) are never there.
func TestCommandLineTools(t *testing.T) {
	want, err := os.ReadFile("testdata/cli-runs.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range Program.KindsWithStatus() {
		if k.Kind == "antigravity" && !strings.Contains(k.SignIn, "agy --gemini_dir ~/.cache/capiflow/antigravity login") {
			t.Errorf("Antigravity is signed in elsewhere: %s", k.SignIn)
		}
	}
	got := record(t)
	if strings.Contains(got, "secret") {
		t.Error("a tool was given the server's settings")
	}
	if got == string(want) {
		return
	}
	g, w := strings.Split(got, "\n"), strings.Split(string(want), "\n")
	for i := range g {
		if i >= len(w) || g[i] != w[i] {
			t.Fatalf("line %d is now\n%s\nand was\n%s", i+1, g[i], strings.Join(w[min(i, len(w)):min(i+1, len(w))], ""))
		}
	}
	t.Fatalf("%d lines, there were %d", len(g), len(w))
}

// record runs each command-line provider against a stand-in and gives what
// the stand-in saw, without what changes from one run to the next.
func record(t *testing.T) string {
	t.Helper()
	bin, err := filepath.Abs("testdata/cli.sh")
	if err != nil {
		t.Fatal(err)
	}
	mcp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"get_workflow"},{"name":"apply_patch"}]}}`))
	}))
	defer mcp.Close()
	var all strings.Builder
	for _, kind := range []string{"codex", "claudecode", "antigravity", "opencode"} {
		home := t.TempDir()
		os.Clearenv()
		for k, v := range map[string]string{"HOME": home, "TMPDIR": home, "PATH": "/usr/bin:/bin", "LANG": "C.UTF-8",
			"CAPIFLOW_MASTER_KEY": "secret", "CAPIFLOW_DATABASE_URL": "secret", "OTHER": "kept"} {
			t.Setenv(k, v)
		}
		p, _, err := NewManager(storeOf{{ID: "p1", Kind: kind, BaseURL: bin, DefaultModel: "m0"}}, nil, llm.EnvConfig{}).Get(t.Context(), "ws", "p1")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = p.Models(t.Context())
		_, _ = p.Stream(t.Context(), llm.Request{System: "sys", Messages: []llm.Message{{Role: "user", Parts: []llm.Part{{Type: "text", Text: "hi"}}}}}, nil)
		for _, session := range []string{"", "session-1"} {
			_, _ = p.(llm.ExternalAgent).Turn(t.Context(), llm.ExternalTurn{SessionID: session, Instructions: "sys", Prompt: "hi", Model: "m-low", Effort: "high",
				MCPURL: mcp.URL + "/mcp", MCPToken: "tok"}, func(llm.ExternalEvent) {})
		}
		seen, err := os.ReadFile(filepath.Join(home, "seen"))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer(home, "HOME", mcp.URL, "MCP").Replace(string(seen))
		text = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`).ReplaceAllString(text, "UUID")
		text = regexp.MustCompile(`(-|/)[0-9]{6,}\b`).ReplaceAllString(text, "${1}N")
		text = regexp.MustCompile(`/[0-9a-f]{16}\b`).ReplaceAllString(text, "/HASH")
		all.WriteString("#### " + kind + "\n" + text)
	}
	return all.String()
}
