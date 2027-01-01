package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
	"github.com/capikit/capiflow/internal/script"
	"github.com/capikit/capiflow/internal/userdata"
	"github.com/capikit/containers"
	"github.com/capikit/netguard"
)

// nodeContext implements nodes.Context for one node execution.
type nodeContext struct {
	ctx     context.Context
	eng     *Engine
	ex      *domain.Execution
	node    domain.Node
	desc    nodes.Descriptor
	in      map[string][]domain.Item
	outputs map[string][]domain.Item
	logs    *logBuffer
	branch  *[]domain.NodeRun // runs of the loop body this step ran
	// kept and path are where the run remembers what this step does; calls
	// counts what it asked of the engine (see nextCall).
	kept  *keeper
	path  string
	calls atomic.Int64
	trail *trail // where the items came from (origin.go)
	// remote is set in the worker process: what comes from the server.
	remote *remoteContext
}

func (c *nodeContext) Ctx() context.Context             { return c.ctx }
func (c *nodeContext) Node() domain.Node                { return c.node }
func (c *nodeContext) WorkspaceID() string              { return c.ex.WorkspaceID }
func (c *nodeContext) ExecutionID() string              { return c.ex.ID }
func (c *nodeContext) Check() bool                      { return c.ex.Check }
func (c *nodeContext) TriggerData() map[string]any      { return c.ex.TriggerData }
func (c *nodeContext) Inputs() map[string][]domain.Item { return c.in }
func (c *nodeContext) LLM() nodes.LLM                   { return c.eng.llm }

func (c *nodeContext) Input() []domain.Item {
	if items, ok := c.in["main"]; ok {
		return items
	}
	var all []domain.Item
	for _, port := range sortedPorts(c.in) {
		all = append(all, c.in[port]...)
	}
	return all
}

func (c *nodeContext) env(item int) *script.Env {
	in := c.Input()
	var cur map[string]any
	if item >= 0 && item < len(in) {
		cur = in[item]
	}
	nodesOut := make(map[string][]map[string]any, len(c.outputs))
	for k, v := range c.outputs {
		nodesOut[k] = v
	}
	return &script.Env{
		JSON: cur, Items: in, ItemIndex: item, Nodes: nodesOut, EnvVars: c.eng.opts.EnvVars,
		Execution: c.executionVars(),
		Workflow:  map[string]any{"id": c.ex.WorkflowID},
		Origin:    func(step string) (map[string]any, error) { return c.itemOf(step, item) },
	}
}

func (c *nodeContext) spec(name string) *nodes.ParamSpec {
	for i := range c.desc.Params {
		if c.desc.Params[i].Name == name {
			return &c.desc.Params[i]
		}
	}
	return nil
}

func (c *nodeContext) Raw(name string) any {
	if v, ok := c.node.Params[name]; ok {
		if s := c.spec(name); s != nil && s.Type == nodes.TKeyValue {
			return nodes.KeyValueList(v) // saved as an object by older versions or the API
		}
		return v
	}
	if s := c.spec(name); s != nil {
		return s.Default
	}
	return nil
}

func (c *nodeContext) Param(name string, item int) (any, error) {
	v := c.Raw(name)
	if s := c.spec(name); s != nil && s.NoExpr {
		return v, nil
	}
	return c.resolve(v, item)
}

// resolve evaluates templates recursively inside strings, maps and lists.
func (c *nodeContext) resolve(v any, item int) (any, error) {
	switch x := v.(type) {
	case string:
		if !script.HasExpression(x) {
			return x, nil
		}
		return c.eng.js.Template(c.ctx, x, c.env(item))
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			r, err := c.resolve(val, item)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			r, err := c.resolve(val, item)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return v, nil
}

func (c *nodeContext) String(name string, item int) (string, error) {
	v, err := c.Param(name, item)
	if err != nil {
		return "", err
	}
	return script.Stringify(v), nil
}

func (c *nodeContext) Number(name string, item int) (float64, error) {
	v, err := c.Param(name, item)
	if err != nil {
		return 0, err
	}
	switch x := v.(type) {
	case float64:
		return x, nil
	case int64:
		return float64(x), nil
	case int:
		return float64(x), nil
	case string:
		if x == "" {
			return 0, nil
		}
		f, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return 0, fmt.Errorf("parameter %s: %q is not a number", name, x)
		}
		return f, nil
	case nil:
		return 0, nil
	}
	return 0, fmt.Errorf("parameter %s is not a number", name)
}

func (c *nodeContext) Bool(name string, item int) (bool, error) {
	v, err := c.Param(name, item)
	if err != nil {
		return false, err
	}
	return nodes.Truthy(v), nil
}

func (c *nodeContext) Eval(expr string, item int) (any, error) {
	return c.eng.js.Eval(c.ctx, expr, c.env(item))
}

func (c *nodeContext) Template(s string, item int) (any, error) {
	return c.eng.js.Template(c.ctx, s, c.env(item))
}

func (c *nodeContext) RunCode(code string, item int, all bool) (any, error) {
	// In "all" mode $json is the first item, as people and models expect
	// when a step gets one item; the whole input is in items.
	env := c.env(item)
	if in := env.Items; all && c.trail != nil {
		env.Same = func(out map[string]any, item int) { c.From(out, in[item]) }
	}
	return c.eng.js.RunCode(c.ctx, code, env, func(s string) {
		c.Log("%s", s)
	})
}

func (c *nodeContext) RunLanguage(lang, code string, item int, all bool) (any, error) {
	env := c.env(item)
	req := script.PythonRequest{Code: code, Items: env.Items, ItemIndex: item, Nodes: env.Nodes, Vars: env.Vars,
		Env: env.EnvVars, Execution: env.Execution, Workflow: env.Workflow}
	if !all {
		req.Item = env.JSON
	}
	rt, ok := c.eng.opts.Runtimes[lang]
	if !ok {
		return nil, fmt.Errorf("unknown code language %q (available: javascript, %s)", lang, strings.Join(script.RuntimeIDs(c.eng.opts.Runtimes), ", "))
	}
	place, err := c.codePlace()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", rt.Label, err)
	}
	runner := &script.Runner{On: place, Timeout: c.eng.opts.CodeTimeout}
	labels := map[string]string{domain.LabelManaged: "true", domain.LabelWorkspace: c.ex.WorkspaceID, domain.LabelWorkflow: c.ex.WorkflowID}
	out, err := runner.Run(c.ctx, rt, code, req, labels, func(s string) { c.Log("%s", s) })
	if all && err == nil {
		c.sameAs(out, env.Items)
	}
	return out, err
}

func (c *nodeContext) Credential() (string, map[string]any, error) {
	if c.node.Credential == "" {
		return "", nil, nil
	}
	if c.remote != nil {
		return c.remote.credential()
	}
	cred, err := c.eng.store.Credential(c.ctx, c.ex.WorkspaceID, c.node.Credential)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil, errors.New("the connection of this step was deleted: choose another one")
	}
	if err != nil {
		return "", nil, fmt.Errorf("read the connection: %w", err)
	}
	if len(c.desc.Credentials) > 0 {
		if !slices.Contains(c.desc.Credentials, cred.Type) {
			return "", nil, fmt.Errorf("the connection %q has type %s, but this step accepts %v", cred.Name, cred.Type, c.desc.Credentials)
		}
	}
	data := map[string]any{}
	if err := c.eng.vault.DecryptJSON(c.ctx, cred.WorkspaceID, cred.Data, &data); err != nil {
		return "", nil, fmt.Errorf("read the connection: %w", err)
	}
	if c.eng.resolve != nil {
		if data, err = c.eng.resolve(c.ctx, cred, data); err != nil {
			return "", nil, err
		}
	}
	return cred.Type, data, nil
}

func (c *nodeContext) Log(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	c.logs.add(msg)
	c.eng.log.Debug(msg, slog.String("node", c.node.Name), slog.String("execution", c.ex.ID))
}

// Audit records an action a node performed (a command on a server, a container started…)
// in the audit trail of the workflow's project.
func (c *nodeContext) Audit(action, target string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["node"] = c.node.Name
	details["mode"] = string(c.ex.Mode)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.eng.store.Audit(ctx, domain.AuditEvent{WorkspaceID: c.ex.WorkspaceID, WorkflowID: c.ex.WorkflowID,
		ExecutionID: c.ex.ID, UserID: c.ex.CreatedBy, Actor: domain.ActorWorkflow, Action: action, Target: target,
		TargetName: target, Details: details}); err != nil {
		c.eng.log.Warn("audit failed", "error", err)
	}
	c.logs.add(fmt.Sprintf("%s %s", action, target))
}

// AtWork counts the parts of the step that work side by side (see
// nodes.PerItem and tree).
func (c *nodeContext) AtWork(more int) { liveOf(c.ctx).turn(more) }

func (c *nodeContext) CallWorkflow(workflowID string, items []domain.Item) ([]domain.Item, error) {
	place := c.nextCall()
	if r := c.kept.at(place); r != nil && r.Ended {
		return c.gaveBack(items, r)
	}
	out, from, err := c.eng.callWorkflow(c.inside(place), c.ex, workflowID, items)
	c.kept.callEnded(c.ctx, place, out, from, nil, err)
	c.trail.handed(items, out, from)
	return out, err
}

// ProjectID is the project of the running workflow ("" when unknown).
func (c *nodeContext) ProjectID() string {
	if c.ex.WorkflowID == "" {
		return ""
	}
	wf, err := c.eng.store.Workflow(c.ctx, c.ex.WorkspaceID, c.ex.WorkflowID)
	if err != nil {
		return ""
	}
	return wf.ProjectID
}

// Docker connects to the daemon named by the step's Docker connection (type
// dockerHost). Without one it uses the local socket, which works only when
// the operating system lets the capiflow local user reach it: access is granted by
// the connection or by the host, not by an capiflow switch.
func (c *nodeContext) Docker() (*containers.Client, error) {
	host := ""
	if typ, data, err := c.Credential(); err != nil {
		return nil, err
	} else if typ == "dockerHost" {
		host, _ = data["host"].(string)
	}
	cli, err := containers.NewGuarded(host)
	if err != nil {
		return nil, fmt.Errorf("docker connection: %w", err)
	}
	return cli, nil
}

func (c *nodeContext) WorkflowID() string { return c.ex.WorkflowID }

// Dial reaches an address through the outbound guard (netguard):
// loopback, metadata and private addresses are refused unless the server
// configuration opens them.
func (c *nodeContext) Dial(ctx context.Context, addr string) (net.Conn, error) {
	return Dial(ctx, addr)
}

// Dial reaches an address as the steps of a workflow do.
func Dial(ctx context.Context, addr string) (net.Conn, error) {
	return netguard.DialTimeout(15*time.Second)(ctx, "tcp", addr)
}

func (c *nodeContext) Tables() (*userdata.Store, error) {
	if c.eng.opts.UserData == nil {
		return nil, errors.New("tables are not available on this server")
	}
	return c.eng.opts.UserData, nil
}
