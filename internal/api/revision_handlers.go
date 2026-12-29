package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/capikit/capiflow/internal/domain"
)

// revisionCtx says who changes a container or an app and from where, so the
// version the change makes records it: a workflow's step, the CLI (capiflow), an
// external agent over MCP, another API client, or else the panel's own page.
// source overrides that guess when set (restart, rollback, file).
func revisionCtx(ctx context.Context, r *http.Request, source string) context.Context {
	if source == "" {
		switch {
		case runFrom(r) != nil:
			source = domain.ChangeWorkflow
		case r.Header.Get("User-Agent") == "capiflow-ctl":
			source = domain.ChangeCLI
		case viaMCP(r):
			source = domain.ChangeMCP
		case strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "):
			source = domain.ChangeAPI
		default:
			source = domain.ChangeForm
		}
	}
	return domain.WithChangeInfo(ctx, domain.ChangeInfo{Source: source, Actor: userFrom(r).ID})
}
