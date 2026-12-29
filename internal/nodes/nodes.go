// Package nodes defines the Node interface, its descriptor (used to render
// forms in the UI and as the schema the agent reads) and the registry.
// Every integration — native Go, declarative manifest, script or MCP —
// implements the same interface, so the engine never knows its origin.
package nodes

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/changes"
	"github.com/capikit/capiflow/internal/docker"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/userdata"
)

// Kind classifies a node.
type Kind string

const (
	KindTrigger Kind = "trigger"
	KindAction  Kind = "action"
	KindLogic   Kind = "logic"
)

// Risk tells the agent policy what running the node can do.
type Risk string

const (
	RiskRead        Risk = "read"
	RiskWrite       Risk = "write"
	RiskDestructive Risk = "destructive"
)

// Level orders risks for comparisons.
func (r Risk) Level() int {
	switch r {
	case RiskWrite:
		return 1
	case RiskDestructive:
		return 2
	}
	return 0
}

// ParamType is the editor used for a parameter.
type ParamType string

const (
	TString     ParamType = "string"
	TNumber     ParamType = "number"
	TBoolean    ParamType = "boolean"
	TOptions    ParamType = "options"
	TJSON       ParamType = "json"
	TCode       ParamType = "code"
	TCollection ParamType = "collection" // list of objects described by Fields
	TKeyValue   ParamType = "keyvalue"   // list of {name, value}
	TWorkflow   ParamType = "workflow"   // id of another workflow in the workspace; its name is taken too (Workflows)
	TTable      ParamType = "table"      // name of a table of the workspace's data
)

// Option is a choice of an options parameter.
type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ParamSpec describes a node parameter.
type ParamSpec struct {
	Name        string    `json:"name"`
	Label       string    `json:"label"`
	Type        ParamType `json:"type"`
	Description string    `json:"description,omitempty"`
	Default     any       `json:"default,omitempty"`
	Required    bool      `json:"required,omitempty"`
	Options     []Option  `json:"options,omitempty"`
	Placeholder string    `json:"placeholder,omitempty"`
	Multiline   bool      `json:"multiline,omitempty"`
	Language    string    `json:"language,omitempty"` // for code: javascript | python | shell | json
	// LanguageFrom names the sibling parameter that chooses the language of
	// a code parameter; LanguageDefaults gives the starter code per language.
	LanguageFrom     string            `json:"languageFrom,omitempty"`
	LanguageDefaults map[string]string `json:"languageDefaults,omitempty"`
	// LanguageEditors maps a language to the editor's syntax highlighting.
	LanguageEditors map[string]string   `json:"languageEditors,omitempty"`
	Fields          []ParamSpec         `json:"fields,omitempty"` // for collection
	ShowIf          map[string][]string `json:"showIf,omitempty"` // show when param in values
	NoExpr          bool                `json:"noExpr,omitempty"` // never evaluated as template
	Secret          bool                `json:"secret,omitempty"` // rendered as a password field
	// Pick says what the value is the name of, so that the panel offers those
	// there are: a kind of thing of the step's capibox (container, job, build,
	// volume, registry), "kind" for the kind its parameter "kind" says, or
	// "capibox" for a connection to one.
	Pick string `json:"pick,omitempty"`
	// Advanced marks a setting most people never touch: the panel keeps it
	// under "Advanced", closed. It must work as it is (not required, or with a default).
	Advanced bool `json:"advanced,omitempty"`
}

// CheckAdvanced refuses settings that "Advanced" would hide although the
// person has to see them: a required one without a default, and one shown only
// because of an advanced choice while it is not advanced itself.
func CheckAdvanced(ps []ParamSpec) error {
	hidden := map[string]bool{}
	for _, p := range ps {
		hidden[p.Name] = p.Advanced
		if p.Advanced && p.Required && p.Default == nil {
			return fmt.Errorf("%q is required and has no default, so it cannot be advanced", p.Name)
		}
	}
	for _, p := range ps {
		for by := range p.ShowIf {
			if hidden[by] && !p.Advanced {
				return fmt.Errorf("%q depends on %q, which is advanced, so it must be advanced too", p.Name, by)
			}
		}
	}
	return nil
}

// DynamicOutputs derives output ports from a collection parameter: one port
// per entry ("0", "1", ...) plus an optional "fallback".
type DynamicOutputs struct {
	Param    string `json:"param"`
	LabelKey string `json:"labelKey,omitempty"`
	Fallback bool   `json:"fallback"`
}

// Descriptor is everything the UI and the agent know about a node type.
type Descriptor struct {
	Type        string `json:"type"`
	Version     int    `json:"version"`
	DisplayName string `json:"displayName"`
	Description string `json:"description"`
	Category    string `json:"category"` // trigger | logic | data | ai | infra | communication | http
	// Product names the outside product an integration talks to (Docker,
	// Telegram, Jenkins...). Only integrations carry product names, so they
	// are found by searching for the product, and the rest of the interface
	// names no other product.
	Product string `json:"product,omitempty"`
	Icon    string `json:"icon"`
	// Brand is the product's logo, as a simple-icons slug ("docker"). The
	// interface draws it instead of Icon, and falls back to Icon when the
	// type has no brand or the logo is not in the interface's set. It only
	// describes the type: stored workflows do not hold it.
	Brand string `json:"brand,omitempty"`
	// Logo and LogoDark are where a module's own logo is served: drawn instead
	// of Brand and Icon.
	Logo     string `json:"logo,omitempty"`
	LogoDark string `json:"logoDark,omitempty"`
	// Community: the step comes from a module capiflow's authors did not
	// check.
	Community bool `json:"community,omitempty"`
	// BrandBy picks the logo from a parameter's value (a git host).
	BrandBy *BrandBy `json:"brandBy,omitempty"`
	Kind    Kind     `json:"kind"`
	Risk    Risk     `json:"risk"`
	// RiskBy refines Risk from a parameter (usually "operation"): listing
	// containers is read, removing them destructive. Risk stays the highest.
	RiskBy         *RiskBy         `json:"riskBy,omitempty"`
	Params         []ParamSpec     `json:"params"`
	Inputs         []string        `json:"inputs"`
	Outputs        []string        `json:"outputs"`
	DynamicOutputs *DynamicOutputs `json:"dynamicOutputs,omitempty"`
	// BranchOutputs are output ports whose steps run inside the step, once
	// per call of Flow.RunBranch (a loop's body), not after it.
	BranchOutputs []string `json:"branchOutputs,omitempty"`
	Credentials   []string `json:"credentials,omitempty"`
	// CredentialOptional: the step also works without a connection (an HTTP
	// call to an open address).
	CredentialOptional bool `json:"credentialOptional,omitempty"`
	// AgentHints are usage notes and examples shown to the agent only.
	AgentHints string `json:"agentHints,omitempty"`
	// Check says the step honours check runs: it is called with
	// Context.Check() true and must then change nothing, returning the
	// items it would return with "changed" and "action" telling what it
	// would do. Steps that change things and do not set it are skipped in
	// a check run.
	Check bool `json:"check,omitempty"`
	// Resumes says the step only steers the run (a loop, a called workflow, a
	// pause) and does everything through the engine, always in the same
	// order. When the server is back after a stop, a run that waited enters
	// such a step again and the engine repeats what it had answered, up to
	// where the step was.
	Resumes bool `json:"-"`
	// Webhook says the trigger listens at a public address capiflow
	// gives the workflow: "module" is /hooks/m/<workflow id> (a module's
	// trigger, see HookTrigger), shown in the editor to paste at the service.
	Webhook string `json:"webhook,omitempty"`
	// Sample is an example of the item the trigger starts a run with: the
	// editor's test runs use it, and the assistant reads its fields.
	Sample   map[string]any `json:"sample,omitempty"`
	Source   string         `json:"source"` // core | native | manifest | script | mcp
	Disabled bool           `json:"disabled,omitempty"`
}

// LacksConnection reports whether a step cannot work yet because no
// connection was chosen for it.
func (d Descriptor) LacksConnection(n domain.Node) bool {
	return len(d.Credentials) > 0 && !d.CredentialOptional && n.Credential == ""
}

// Result maps output port names to items.
type Result map[string][]domain.Item

// Main builds a result on the "main" port.
func Main(items []domain.Item) Result { return Result{"main": items} }

// LLM lets nodes call a configured model.
type LLM interface {
	Complete(ctx context.Context, req CompleteRequest) (string, error)
}

// CompleteRequest is a single-turn completion request from a node.
type CompleteRequest struct {
	WorkspaceID string
	ProviderID  string
	Model       string
	System      string
	Prompt      string
	JSON        bool
	MaxTokens   int
	// Schema asks for a JSON object matching this JSON schema. Providers
	// that support it constrain the answer (a grammar on llama.cpp); the
	// others ignore it, so callers still describe the shape in the prompt
	// and validate the answer.
	Schema map[string]any
	// Temperature is the sampling temperature; nil keeps the provider's.
	Temperature *float64
}

// Context is what the engine gives a node while it runs.
type Context interface {
	Ctx() context.Context
	Node() domain.Node
	WorkspaceID() string
	ExecutionID() string
	// Check reports a check run: change nothing, say what would change
	// (see Descriptor.Check).
	Check() bool
	TriggerData() map[string]any

	// Input returns items on the "main" input; Inputs returns every port.
	Input() []domain.Item
	Inputs() map[string][]domain.Item

	// Param evaluates a parameter for item i (templates resolved). Missing
	// params fall back to the descriptor default.
	Param(name string, item int) (any, error)
	String(name string, item int) (string, error)
	Number(name string, item int) (float64, error)
	Bool(name string, item int) (bool, error)
	// Raw returns the unevaluated parameter.
	Raw(name string) any
	// Eval evaluates a JavaScript expression for item i.
	Eval(expr string, item int) (any, error)
	// Template resolves {{ }} blocks in s for item i.
	Template(s string, item int) (any, error)
	// RunCode executes a Code-node program.
	RunCode(code string, item int, all bool) (any, error)
	// RunLanguage executes a Code-node program in another language, in a
	// container of the language's image: of the capibox, or of Docker.
	RunLanguage(lang, code string, item int, all bool) (any, error)

	// Credential decrypts the node's credential.
	Credential() (string, map[string]any, error)
	LLM() LLM
	// Docker returns the daemon client, or an error when Docker is disabled.
	Docker() (*docker.Client, error)
	// Capibox opens the capibox of a connection: the one the step was given,
	// else the one called name, else the only one the workspace has.
	Capibox(name string) (*capibox.Client, error)
	// Dial opens a TCP connection to host:port for a step, through the
	// outbound guard.
	Dial(ctx context.Context, addr string) (net.Conn, error)
	// Tables returns the workspace's own data (tables of rows), kept apart
	// from capiflow's database.
	Tables() (*userdata.Store, error)
	// Files applies YAML files, acting as the person who answers for the run.
	Files() (Files, error)
	// ProjectID is the project of the running workflow.
	ProjectID() string
	WorkflowID() string
	// CallWorkflow runs another workflow of the workspace with items as its
	// input and returns the items its last steps produced.
	CallWorkflow(workflowID string, items []domain.Item) ([]domain.Item, error)
	Log(format string, args ...any)
	// Audit records an action with an effect outside capiflow (a container
	// created, an image removed…) in the project's audit trail.
	Audit(action, target string, details map[string]any)
}

// From tells the run which items of its input a step made an item from (none:
// from all of them together), so that $("Step").item in a later step finds its
// way back. It needs no word when the step passes the item on as it is, gives
// one item for each it got, in the same order, or goes through them with
// PerItem.
func From(c Context, out domain.Item, in ...domain.Item) {
	if f, ok := c.(interface {
		From(out domain.Item, in ...domain.Item)
	}); ok {
		f.From(out, in...)
	}
}

// Node is a block type.
type Node interface {
	Descriptor() Descriptor
	Execute(c Context) (Result, error)
}

// CredentialType describes a kind of secret and the form to collect it.
type CredentialType struct {
	Name        string      `json:"name"`
	DisplayName string      `json:"displayName"`
	Icon        string      `json:"icon"`
	Fields      []ParamSpec `json:"fields"`
	Secret      []string    `json:"-"` // field names never echoed back
	// OAuth, when set, makes this a connection that signs in to an account:
	// the person authorizes it in the browser and steps get accessToken.
	OAuth *OAuthSpec `json:"oauth,omitempty"`
	// Tests: the server can try the connection without a step
	// (POST /credentials/{id}/test).
	Tests bool `json:"tests,omitempty"`
}

// OAuthSpec says how a connection signs in to an account (OAuth 2,
// authorization code). Addresses may name the connection's own fields in
// braces ({tenant}).
type OAuthSpec struct {
	AuthURL  string   `json:"authUrl"`
	TokenURL string   `json:"tokenUrl"`
	Scopes   []string `json:"scopes,omitempty"`
	// Params are extra values for the authorization address (access_type=offline...).
	Params map[string]string `json:"params,omitempty"`
	// ClientAuth says where the token request carries the client's secret:
	// "body" (default) or "header".
	ClientAuth string `json:"clientAuth,omitempty"`
	// Help is shown next to the address to register at the service.
	Help string `json:"help,omitempty"`
}

// Registry holds node and credential types.
type Registry struct {
	mu    sync.RWMutex
	nodes map[string]Node
	creds map[string]CredentialType
	shelf map[string]Shelved // steps of official modules not installed here
	// pending: the list of official modules did not arrive yet, so an unknown
	// type may belong to one of them.
	pending bool
}

// Shelved is a step of an official module that is not installed.
type Shelved struct {
	Descriptor
	Module string // the module's name, as people read it
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{nodes: map[string]Node{}, creds: map[string]CredentialType{}, shelf: map[string]Shelved{}}
}

// Shelve notes the steps of an official module that is not installed, so an
// unknown type can say which module brings it.
func (r *Registry) Shelve(ns []Node, module string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range ns {
		d := n.Descriptor()
		r.shelf[d.Type] = Shelved{Descriptor: d, Module: module}
	}
}

// Unshelve forgets them (the module was installed).
func (r *Registry) Unshelve(types []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range types {
		delete(r.shelf, t)
	}
}

// Pending says whether the list of official modules is still to arrive.
func (r *Registry) Pending(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = on
}

// ShelvedModule is the official module that brings typ and is not installed, or "".
func (r *Registry) ShelvedModule(typ string) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.shelf[typ].Module
}

// UnknownType is the error for a step type the registry does not hold.
func (r *Registry) UnknownType(typ string) error {
	if m := r.ShelvedModule(typ); m != "" {
		return fmt.Errorf("step type %s belongs to the official module %s, which is not installed; an administrator installs it in Settings > Server > Modules", typ, m)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.pending && !Retired(typ) {
		return fmt.Errorf("%w; it may belong to an official module: their list was not downloaded yet, see Settings > Server > Modules", UnknownType(typ))
	}
	return UnknownType(typ)
}

// Register adds node types; a later registration replaces an earlier one.
func (r *Registry) Register(ns ...Node) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range ns {
		r.nodes[n.Descriptor().Type] = n
	}
}

// Unregister removes node and credential types (an uninstalled module).
func (r *Registry) Unregister(types, creds []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range types {
		delete(r.nodes, t)
	}
	for _, c := range creds {
		delete(r.creds, c)
	}
}

// RegisterCredential adds credential types.
func (r *Registry) RegisterCredential(cs ...CredentialType) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range cs {
		r.creds[c.Name] = c
	}
}

// Get returns a node type.
func (r *Registry) Get(typ string) (Node, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	n, ok := r.nodes[typ]
	return n, ok
}

// Credential returns a credential type.
func (r *Registry) Credential(name string) (CredentialType, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.creds[name]
	return c, ok
}

// List returns all descriptors sorted by category then name.
func (r *Registry) List() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Descriptor, 0, len(r.nodes))
	for _, n := range r.nodes {
		out = append(out, n.Descriptor())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Category != out[j].Category {
			return categoryOrder(out[i].Category) < categoryOrder(out[j].Category)
		}
		return out[i].DisplayName < out[j].DisplayName
	})
	return out
}

// Credentials lists credential types.
func (r *Registry) Credentials() []CredentialType {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]CredentialType, 0, len(r.creds))
	for _, c := range r.creds {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DisplayName < out[j].DisplayName })
	return out
}

// OutputsFor returns the concrete output ports of a node instance.
func OutputsFor(d Descriptor, n domain.Node) []string {
	if d.DynamicOutputs == nil {
		return d.Outputs
	}
	var ports []string
	if list, ok := n.Params[d.DynamicOutputs.Param].([]any); ok {
		for i := range list {
			ports = append(ports, fmt.Sprint(i))
		}
	}
	if d.DynamicOutputs.Fallback {
		ports = append(ports, "fallback")
	}
	return ports
}

// Ports tells the inputs and outputs of a step (a domain.Ports): known is
// false when nothing here brings its type now.
func (r *Registry) Ports(n domain.Node) (inputs, outputs []string, known bool) {
	t, ok := r.Get(n.Type)
	if !ok {
		return nil, nil, false
	}
	d := t.Descriptor()
	return d.Inputs, OutputsFor(d, n), true
}

func categoryOrder(c string) int {
	order := []string{"trigger", "logic", "data", "http", "ai", "communication", "infra"}
	for i, x := range order {
		if x == c {
			return i
		}
	}
	return len(order)
}

// Truthy converts a JS-ish value to bool.
func Truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != "" && x != "false" && x != "0"
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case []any:
		return true
	case map[string]any:
		return true
	}
	return true
}

// ToItems converts a script result (array of {json} or plain objects) into
// items.
func ToItems(v any) ([]domain.Item, error) {
	switch x := v.(type) {
	case nil:
		return []domain.Item{}, nil
	case []any:
		out := make([]domain.Item, 0, len(x))
		for _, e := range x {
			m, ok := e.(map[string]any)
			if !ok {
				out = append(out, domain.Item{"value": e})
				continue
			}
			if j, ok := m["json"].(map[string]any); ok && len(m) <= 2 {
				out = append(out, j)
			} else {
				out = append(out, m)
			}
		}
		return out, nil
	case map[string]any:
		if j, ok := x["json"].(map[string]any); ok && len(x) <= 2 {
			return []domain.Item{j}, nil
		}
		return []domain.Item{x}, nil
	default:
		return []domain.Item{{"value": x}}, nil
	}
}

// RiskBy maps the values of one parameter to a risk level.
type RiskBy struct {
	Param  string          `json:"param"`
	Values map[string]Risk `json:"values"`
}

// RiskFor is the risk of one configured node: the level for its parameter
// value when the descriptor declares RiskBy, otherwise the descriptor's Risk.
func RiskFor(d Descriptor, n domain.Node) Risk {
	if d.RiskBy == nil {
		return d.Risk
	}
	v, ok := n.Params[d.RiskBy.Param].(string)
	if !ok {
		for _, p := range d.Params {
			if p.Name == d.RiskBy.Param {
				v, _ = p.Default.(string)
			}
		}
	}
	if strings.Contains(v, "{{") { // decided at run time: assume the worst
		return d.Risk
	}
	if r, ok := d.RiskBy.Values[v]; ok {
		return r
	}
	return d.Risk
}

// BrandBy maps the values of one parameter to a brand logo (a simple-icons
// slug): the git trigger shows the logo of the host it listens to.
type BrandBy struct {
	Param  string            `json:"param"`
	Values map[string]string `json:"values"`
}

// ApplyFiles is the type of the step that applies YAML files.
const ApplyFiles = "files.apply"

// Files applies YAML files as capiflow apply does (tables, workflows and
// apps) for a running step. It acts as a person: who published the version
// that runs, or who is testing the draft, with what that person may do now.
type Files interface {
	Apply(ctx context.Context, files []File, opt FilesOpts) ([]Applied, error)
}

// File is a YAML file with the name people know it by.
type File struct {
	Name string
	Data []byte
}

// FilesOpts are how files are applied.
type FilesOpts struct {
	DryRun bool // only say what would change
	// Capibox applies the documents that belong to a capibox (kind: container,
	// domain…), each as a file of its own, all together and before the others.
	// Nil: files that have them are refused.
	Capibox func(ctx context.Context, docs []File, dryRun bool) ([]Applied, error)
}

// Applied is what applying did (or would do) to one resource of the files.
type Applied struct {
	File    string // the name of the file it is in
	Kind    string // table, workflow or app; container, domain… of a capibox
	Name    string
	Action  string // created, updated or unchanged
	Changes []changes.Change
	Notes   []string // what the person who wrote the file should look at
	Version int      // the version a workflow was published as
}

// Changed reports whether it was not already as its file says.
func (a Applied) Changed() bool { return a.Action != "unchanged" }
