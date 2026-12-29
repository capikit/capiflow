package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/netguard"
	"github.com/capikit/capiflow/internal/script"
)

// CapiboxConnection is the type of the connections to a capibox.
const CapiboxConnection = "capibox"

// What asks a capibox: trusted for the address the administrator gave for the
// whole server, guarded for one that a workspace chose. Neither has a time
// limit of its own: a container may run for long.
var (
	trusted = &http.Client{}
	guarded = netguard.Client(0)
)

// ErrNoCapibox means that a workspace has no connection to a capibox.
var ErrNoCapibox = domain.Invalid("", "this workspace has no connection to a capibox: make one in Connections, with the address of the capibox and an API key made there")

// severalError means that a workspace has more than one, and none was chosen.
type severalError struct{ names []string }

func (e *severalError) Error() string {
	return fmt.Sprintf("this workspace has several connections to a capibox (%s): choose one", strings.Join(e.names, ", "))
}

// Unwrap makes it a mistake of who asks, like the others of this file.
func (e *severalError) Unwrap() error { return domain.Invalid("", e.Error()) }

// SetServerCapibox sets what gives the capibox the whole server is linked to:
// where the code of other languages runs, and what answers at the addresses
// of the apps.
func (e *Engine) SetServerCapibox(f func() (capibox.Link, bool)) { e.serverBox = f }

// ServerCapibox opens the capibox the server is linked to; nil when it is
// linked to none.
func (e *Engine) ServerCapibox() (*capibox.Client, error) {
	if e.serverBox == nil {
		return nil, nil
	}
	link, ok := e.serverBox()
	if !ok {
		return nil, nil
	}
	return capibox.New(link, trusted)
}

// OpenCapibox opens a capibox with the values of a connection. The address
// the administrator linked the server to is reached wherever it is.
func (e *Engine) OpenCapibox(data map[string]any) (*capibox.Client, error) {
	text := func(k string) string { s, _ := data[k].(string); return s }
	link := capibox.Link{URL: text("url"), Key: text("apiKey"), Workspace: text("workspace")}
	hc := guarded
	if e.serverBox != nil {
		if own, ok := e.serverBox(); ok && capibox.SameAddress(own.URL, link.URL) {
			hc = trusted
		}
	}
	return capibox.New(link, hc)
}

// Capibox opens the capibox of a connection of a workspace, by its id or its
// name; with neither, the only one the workspace has.
func (e *Engine) Capibox(ctx context.Context, workspaceID, ref string) (*capibox.Client, error) {
	c, err := e.capiboxConnection(ctx, workspaceID, strings.TrimSpace(ref))
	if err != nil {
		return nil, err
	}
	data, err := e.CredentialData(ctx, workspaceID, c.ID)
	if err != nil {
		return nil, fmt.Errorf("read the connection %q: %w", c.Name, err)
	}
	box, err := e.OpenCapibox(data)
	if err != nil {
		return nil, domain.Invalid("", fmt.Sprintf("the connection %q: %v", c.Name, err))
	}
	return box, nil
}

func (e *Engine) capiboxConnection(ctx context.Context, workspaceID, ref string) (domain.Credential, error) {
	all, err := e.store.ListCredentials(ctx, workspaceID)
	if err != nil {
		return domain.Credential{}, err
	}
	var boxes []domain.Credential
	var names []string
	for _, c := range all {
		switch {
		case c.Type != CapiboxConnection:
			continue
		case ref != "" && (c.ID == ref || strings.EqualFold(c.Name, ref)):
			return c, nil
		}
		boxes, names = append(boxes, c), append(names, c.Name)
	}
	switch {
	case ref != "" && len(boxes) > 0:
		return domain.Credential{}, domain.Invalid("", fmt.Sprintf("this workspace has no connection to a capibox called %q (it has: %s)", ref, strings.Join(names, ", ")))
	case len(boxes) == 0:
		return domain.Credential{}, ErrNoCapibox
	case len(boxes) > 1:
		return domain.Credential{}, &severalError{names}
	}
	return boxes[0], nil
}

// Capibox opens the capibox of the step's connection, else the one called
// name, else the only one the workspace has.
func (c *nodeContext) Capibox(name string) (*capibox.Client, error) {
	typ, data, err := c.Credential()
	if err != nil {
		return nil, err
	}
	if typ == CapiboxConnection {
		return c.eng.OpenCapibox(data)
	}
	return c.eng.Capibox(c.ctx, c.ex.WorkspaceID, name)
}

// codePlace is where the code of a step runs, when it is not JavaScript: the
// capibox of the step's connection, the only one the workspace has, the one
// the server is linked to, or Docker. Who writes code need not know of any of
// them: one has to be chosen only when nothing else is left.
func (c *nodeContext) codePlace() (script.Place, error) {
	if c.node.Credential != "" {
		box, err := c.Capibox("")
		return script.OnCapibox{Client: box}, err
	}
	var several *severalError
	box, err := c.eng.Capibox(c.ctx, c.ex.WorkspaceID, "")
	if errors.Is(err, ErrNoCapibox) || errors.As(err, &several) {
		box, err = c.eng.ServerCapibox()
	}
	switch {
	case err != nil:
		return nil, err
	case box != nil:
		return script.OnCapibox{Client: box}, nil
	case c.eng.opts.Docker != nil:
		return script.OnDocker{Client: c.eng.opts.Docker}, nil
	case several != nil:
		return nil, several
	}
	return nil, errors.New("it runs in a container, and there is nowhere to run one: link this server to a capibox (Settings > Server > capibox), or make a connection to one in this workspace")
}
