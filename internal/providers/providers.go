// Package providers has the AI providers of each workspace: those kept in the
// database, with their sealed keys, and those of the server's settings. What
// speaks to them is github.com/capikit/assistant/llm.
package providers

import (
	"context"
	"errors"
	"fmt"

	"github.com/capikit/assistant/llm"
	"github.com/capikit/capiflow/internal/crypto"
	"github.com/capikit/capiflow/internal/domain"
)

// Program is what the command-line providers know capiflow by. The sign-in of
// Antigravity is kept in a folder of this name, and the variables that begin
// with it (CAPIFLOW_MASTER_KEY) never reach any of them.
var Program = llm.Program{Name: "capiflow"}

// Store loads configured providers.
type Store interface {
	ListProviders(ctx context.Context, workspaceID string) ([]domain.LLMProvider, error)
	Provider(ctx context.Context, workspaceID, id string) (domain.LLMProvider, error)
}

// ErrNoProvider says the workspace has no AI provider yet, and where to add
// one. It is the person's next step, not a fault of the server.
var ErrNoProvider = errors.New("no AI provider is configured: add one in Settings → Workspace → AI providers")

// Manager resolves the providers of a workspace.
type Manager struct{ *llm.Manager }

// NewManager creates a manager.
func NewManager(store Store, vault *crypto.Vault, env llm.EnvConfig) *Manager {
	m, err := llm.NewManager(Program, stored{store, vault}, env)
	if err != nil { // only a program without a proper name is refused
		panic(err)
	}
	return &Manager{m}
}

// Get resolves a provider by id; an empty id picks the first available.
func (m *Manager) Get(ctx context.Context, workspaceID, id string) (llm.Provider, llm.Info, error) {
	p, info, err := m.Manager.Get(ctx, workspaceID, id)
	if errors.Is(err, llm.ErrNoProvider) {
		err = ErrNoProvider
	}
	return p, info, err
}

// Build constructs the provider a spec describes, as the manager that gave the
// spec did, in the assistant's own process.
func Build(s llm.Spec) (llm.Provider, error) { return Program.Build(s) }

// stored gives what the database has in the values llm knows.
type stored struct {
	store Store
	vault *crypto.Vault
}

func (s stored) ListProviders(ctx context.Context, workspaceID string) ([]llm.Config, error) {
	ps, err := s.store.ListProviders(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]llm.Config, len(ps))
	for i, p := range ps {
		out[i] = s.config(workspaceID, p)
	}
	return out, nil
}

func (s stored) Provider(ctx context.Context, workspaceID, id string) (llm.Config, error) {
	p, err := s.store.Provider(ctx, workspaceID, id)
	if err != nil {
		return llm.Config{}, err
	}
	return s.config(workspaceID, p), nil
}

func (s stored) config(workspaceID string, p domain.LLMProvider) llm.Config {
	c := llm.Config{ID: p.ID, Kind: p.Kind, Name: p.Name, BaseURL: p.BaseURL, DefaultModel: p.DefaultModel}
	if len(p.APIKey) > 0 {
		c.Key = func(ctx context.Context) (string, error) {
			b, err := s.vault.Decrypt(ctx, workspaceID, p.APIKey)
			if err != nil {
				return "", fmt.Errorf("decrypt provider key: %w", err)
			}
			return string(b), nil
		}
	}
	return c
}
