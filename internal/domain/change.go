package domain

import "context"

// Where a change came from: what a version of an app says made it.
const (
	ChangeForm      = "form"      // the panel
	ChangeCLI       = "cli"       // the capiflow command
	ChangeYAML      = "yaml"      // an applied file
	ChangeWorkflow  = "workflow"  // a step of a running workflow
	ChangeAssistant = "assistant" // the AI assistant
	ChangeAPI       = "api"       // the REST API, no more specific
	ChangeMCP       = "mcp"       // an external agent over MCP
)

// ChangeInfo says who changes something and from where; the store records it
// with the version the change makes.
type ChangeInfo struct {
	Source       string
	Actor        string
	RestoredFrom int
}

type changeInfoKey struct{}

// WithChangeInfo attaches who and where to the changes made with ctx.
func WithChangeInfo(ctx context.Context, info ChangeInfo) context.Context {
	return context.WithValue(ctx, changeInfoKey{}, info)
}

// ChangeInfoFrom returns what WithChangeInfo attached, and whether anything
// was.
func ChangeInfoFrom(ctx context.Context) (ChangeInfo, bool) {
	info, ok := ctx.Value(changeInfoKey{}).(ChangeInfo)
	return info, ok
}
