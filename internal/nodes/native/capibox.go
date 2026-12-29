package native

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/capikit/capiflow/internal/capibox"
	"github.com/capikit/capiflow/internal/domain"
	"github.com/capikit/capiflow/internal/nodes"
)

// The steps that ask a capibox: run a container once, run a job, build an
// image, act on what it runs. A capibox keeps itself: capiflow says what to
// do and hears how it went.

// capiboxType is the connection to a capibox.
func capiboxType() nodes.CredentialType {
	return nodes.CredentialType{Name: "capibox", DisplayName: "capibox", Icon: "boxes", Fields: []nodes.ParamSpec{
		{Name: "url", Label: "Address", Type: nodes.TString, Required: true, Placeholder: "http://192.0.2.10:7171", Description: "The one you open its panel at."},
		{Name: "apiKey", Label: "API key", Type: nodes.TString, Required: true, Secret: true,
			Description: "Made in the capibox, in Settings > My account > API keys. What the key may do there, the steps may do."},
		{Name: "workspace", Label: "Workspace", Type: nodes.TString, Description: "Its name in the capibox. Only when the key reaches more than one."},
	}, Secret: []string{"apiKey"}}
}

// capiboxParam chooses the capibox in a step whose connection is of
// something else.
func capiboxParam() nodes.ParamSpec {
	return nodes.ParamSpec{Name: "capibox", Advanced: true, Label: "capibox", Type: nodes.TString, NoExpr: true, Placeholder: "Server at the office", Pick: "capibox",
		Description: "The name of the connection. Empty: the only one this workspace has."}
}

// namedCapibox opens the capibox that capiboxParam names.
func namedCapibox(c nodes.Context) (*capibox.Client, error) {
	name, _ := c.Raw("capibox").(string)
	return c.Capibox(strings.TrimSpace(name))
}

// ownCapibox opens the capibox of the step's connection.
func ownCapibox(c nodes.Context) (*capibox.Client, error) { return c.Capibox("") }

const capiboxHint = `It works in a capibox (the program that runs a server's containers) through a connection of the type capibox; without one chosen, the only one of the workspace. `

func capiboxSteps() []nodes.Node {
	return []nodes.Node{gitFetch(), applyFiles(), capiboxBuild(), capiboxAction(), capiboxJob(), capiboxRun()}
}

// --- run a container once -----------------------------------------------------

func capiboxRun() nodes.Node {
	return define(nodes.Descriptor{
		Type: "capibox.run", DisplayName: "Run a container once", Category: "infra", Icon: "box", Risk: nodes.RiskDestructive, Check: true,
		Description: "Runs a program from an image in the capibox, to its end, and passes on what it wrote. The container is removed afterwards.",
		Credentials: []string{"capibox"}, CredentialOptional: true,
		Params: []nodes.ParamSpec{
			{Name: "image", Label: "Image", Type: nodes.TString, Required: true, Placeholder: "alpine:3"},
			{Name: "command", Label: "Command", Type: nodes.TString, Placeholder: `sh -c "wc -l /data/list.txt"`,
				Description: "Empty: the image's own. Quotes group what goes together."},
			{Name: "env", Label: "Environment variables", Type: nodes.TKeyValue},
			{Name: "stdin", Label: "Input", Type: nodes.TString, Multiline: true, Placeholder: "{{ $json.text }}",
				Description: "What the program reads, as if it was typed to it."},
			{Name: "volumes", Label: "Volumes", Type: nodes.TCollection, Fields: []nodes.ParamSpec{
				{Name: "source", Label: "Volume", Type: nodes.TString, Placeholder: "shop-src", Pick: "volume"},
				{Name: "target", Label: "Path in the container", Type: nodes.TString, Placeholder: "/data"},
				{Name: "readOnly", Label: "Read only", Type: nodes.TBoolean}}},
			{Name: "network", Advanced: true, Label: "Network", Type: nodes.TOptions, Default: "private", NoExpr: true, Options: []nodes.Option{
				{Value: "private", Label: "The workspace's, with internet"}, {Value: "none", Label: "None"}}},
			{Name: "workDir", Advanced: true, Label: "Folder it starts in", Type: nodes.TString, Placeholder: "/data"},
			{Name: "registry", Advanced: true, Label: "Login of a private registry", Type: nodes.TString, Placeholder: "ghcr", Pick: "registry",
				Description: "Its name in the capibox, for an image that is not public."},
			{Name: "timeout", Advanced: true, Label: "Timeout (seconds)", Type: nodes.TNumber, Default: 300, NoExpr: true},
			{Name: "memoryMb", Advanced: true, Label: "Memory limit (MB)", Type: nodes.TNumber, Default: 512},
			{Name: "cpus", Advanced: true, Label: "CPU limit", Type: nodes.TNumber, Default: 1},
			{Name: "failOnError", Advanced: true, Label: "Stop the workflow when it fails", Type: nodes.TBoolean, Default: true, NoExpr: true},
			concurrencyParam(),
		},
		AgentHints: capiboxHint + `Runs once per input item. Output: {"exitCode","stdout","stderr"}. The program does whatever its image and command do, in volumes too: the user must approve before you run it. ` +
			`For work with a definition of its own, a schedule or retries, make a job in the capibox and use capibox.job. To compute with the items, the Code step is simpler: it runs Python and others. ` +
			`Example: {"image":"alpine:3","command":"sh -c \"wc -l /data/list.txt\"","volumes":[{"source":"lists","target":"/data","readOnly":true}]}.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		box, err := ownCapibox(c)
		if err != nil {
			return nil, err
		}
		fail, _ := c.Bool("failOnError", 0)
		out, err := perItem(c, intParam(c, "concurrency", 1), func(i int, _ domain.Item) ([]domain.Item, error) {
			once, err := onceOf(c, i)
			if err != nil {
				return nil, err
			}
			if c.Check() {
				return []domain.Item{{"image": once.Image, "changed": true, "action": "run"}}, nil
			}
			got, err := box.Once(c.Ctx(), once, func(s string) { c.Log("%s", s) }, nil)
			if err != nil {
				if tail := lastLines(got.Stderr, 20); tail != "" {
					err = fmt.Errorf("%w\n%s", err, tail)
				}
				return nil, err
			}
			c.Audit("capibox.run", once.Image, map[string]any{"exitCode": got.ExitCode})
			if got.Cut {
				c.Log("It wrote more than is kept of a run: only the beginning is passed on")
			}
			if fail && got.ExitCode != 0 {
				return nil, fmt.Errorf("it ended with code %d: %s", got.ExitCode, lastLines(cmp.Or(strings.TrimSpace(got.Stderr), got.Stdout), 20))
			}
			return []domain.Item{{"exitCode": got.ExitCode, "stdout": got.Stdout, "stderr": got.Stderr}}, nil
		})
		return nodes.Main(out), err
	})
}

func onceOf(c nodes.Context, i int) (capibox.Once, error) {
	var o capibox.Once
	var command, network string
	for name, to := range map[string]*string{"image": &o.Image, "command": &command, "workDir": &o.WorkDir, "registry": &o.Registry, "network": &network} {
		v, err := c.String(name, i)
		if err != nil {
			return o, err
		}
		*to = strings.TrimSpace(v)
	}
	if o.Image == "" {
		return o, errors.New("set the image, like alpine:3")
	}
	if network == "none" {
		o.Network = "none"
	}
	var err error
	if o.Command, err = splitArgs(command); err != nil {
		return o, err
	}
	if o.Env, err = keyValues(c, "env", i); err != nil {
		return o, err
	}
	if o.Stdin, err = c.String("stdin", i); err != nil {
		return o, err
	}
	rows, err := collection(c, "volumes", i)
	if err != nil {
		return o, err
	}
	for _, r := range rows {
		from, to := str(r["source"]), str(r["target"])
		if from == "" && to == "" {
			continue
		}
		if from == "" || !strings.HasPrefix(to, "/") {
			return o, errors.New("a volume needs its name and a path in the container, like /data")
		}
		if nodes.Truthy(r["readOnly"]) {
			to += ":ro"
		}
		o.Volumes = append(o.Volumes, from+":"+to)
	}
	o.Timeout = time.Duration(max(intParam(c, "timeout", 300), 1)) * time.Second
	if n, err := c.Number("memoryMb", i); err == nil {
		o.MemoryMB = int64(n)
	}
	if n, err := c.Number("cpus", i); err == nil {
		o.CPUs = n
	}
	return o, nil
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// --- run a job ------------------------------------------------------------------

func capiboxJob() nodes.Node {
	return define(nodes.Descriptor{
		Type: "capibox.job", DisplayName: "Run job", Category: "infra", Icon: "play", Risk: nodes.RiskWrite, Check: true,
		Description: "Runs a job of the capibox (a container that works until it finishes) and passes on its result.",
		Credentials: []string{"capibox"}, CredentialOptional: true,
		Params: []nodes.ParamSpec{
			{Name: "job", Label: "Job", Type: nodes.TString, Placeholder: "render-video", Required: true, Pick: "job", Description: "Its name in the capibox."},
			{Name: "env", Label: "Extra environment variables", Type: nodes.TKeyValue,
				Description: "Added to the job's own variables for this run, e.g. the id of the item to process."},
			{Name: "wait", Label: "Wait until it finishes", Type: nodes.TBoolean, Default: true},
			{Name: "failOnError", Advanced: true, Label: "Stop the workflow when the job fails", Type: nodes.TBoolean, Default: true, ShowIf: map[string][]string{"wait": {"true"}}},
		},
		AgentHints: capiboxHint + `The job is made there (its panel, or a file with kind: job applied with files.apply). ` +
			`Use jobs for heavy or long work in a container (render a video, transcode audio, run a script with its own image) and share files through volumes. ` +
			`When waiting, a job with retries is tried again after failures and the step gets the final attempt. ` +
			`Output: {"job","run","status":"success|error|running","exitCode","output" (end of its logs),"error","attempt","attempts"}. ` +
			`Example: {"job":"render-video","env":[{"name":"VIDEO_ID","value":"{{ $json.id }}"}]}.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		box, err := ownCapibox(c)
		if err != nil {
			return nil, err
		}
		out, err := perItem(c, 1, func(i int, _ domain.Item) ([]domain.Item, error) {
			name, err := nameOf(c, "job", i)
			if err != nil {
				return nil, err
			}
			env, err := keyValues(c, "env", i)
			if err != nil {
				return nil, err
			}
			if c.Check() {
				if _, err := box.Get(c.Ctx(), "job", name); err != nil {
					return nil, err
				}
				return []domain.Item{{"job": name, "changed": true, "action": "run"}}, nil
			}
			var run capibox.Run
			var args map[string]any
			if len(env) > 0 {
				args = map[string]any{"env": env}
			}
			if err := box.Act(c.Ctx(), "job", name, "run", args, &run); err != nil {
				return nil, err
			}
			c.Audit("capibox.job.run", name, map[string]any{"run": run.ID})
			if wait, _ := c.Bool("wait", i); wait {
				w, err := box.Wait(c.Ctx(), "job", name, run.ID)
				if c.Ctx().Err() != nil {
					stopThere(box, "job", name, map[string]any{"run": run.ID})
				}
				if err != nil {
					return nil, err
				}
				if w.Run != nil {
					run = *w.Run
				}
				if fail, _ := c.Bool("failOnError", i); fail && !w.Works {
					return nil, fmt.Errorf("job %s failed: %s\n%s", name, cmp.Or(run.Error, w.Problem), lastLines(run.Output, 20))
				}
			}
			return []domain.Item{{"job": name, "run": run.ID, "status": run.Status, "exitCode": run.ExitCode,
				"output": run.Output, "error": run.Error, "attempt": run.Attempt, "attempts": run.Attempts}}, nil
		})
		return nodes.Main(out), err
	})
}

// nameOf reads the name of something of the capibox.
func nameOf(c nodes.Context, param string, i int) (string, error) {
	name, err := c.String(param, i)
	if err != nil {
		return "", err
	}
	if name = strings.ToLower(strings.TrimSpace(name)); name == "" {
		return "", fmt.Errorf("set the name of the %s", param)
	}
	return name, nil
}

// stopThere stops what a run that was stopped had begun in the capibox.
func stopThere(box *capibox.Client, kind, name string, args map[string]any) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = box.Act(ctx, kind, name, "stop", args, nil)
}

// --- build an image ---------------------------------------------------------------

func capiboxBuild() nodes.Node {
	return define(nodes.Descriptor{
		Type: "capibox.build", DisplayName: "Build image", Category: "infra", Icon: "hammer", Risk: nodes.RiskWrite, Check: true,
		Description: "Builds one of the images the capibox knows how to build, and waits for the result.",
		Credentials: []string{"capibox"}, CredentialOptional: true,
		Params: []nodes.ParamSpec{
			{Name: "build", Label: "Build", Type: nodes.TString, Required: true, Placeholder: "shop", Pick: "build", Description: "Its name in the capibox."},
			{Name: "noCache", Advanced: true, Label: "Build every step again", Type: nodes.TBoolean, Default: false},
			{Name: "failOnError", Advanced: true, Label: "Stop the workflow when the build fails", Type: nodes.TBoolean, Default: true},
		},
		AgentHints: capiboxHint + `Builds a definition of the kind build, once however many items ask for it (a file with kind: build applied with files.apply; its context is a folder of a volume, e.g. where git.fetch put the code: context: {volume, path, dockerfile: Dockerfile} builds from the repository's own Dockerfile). ` +
			`Output: {"build","image" (use it as a container's or job's image: local/shop:latest),"status":"ready|failed","imageId","cached","steps","output" (end of the build log),"error"}. ` +
			`To deploy what was built, follow with capibox.action (restart the container that runs the image, or roll it back).`,
	}, func(c nodes.Context) (nodes.Result, error) {
		box, err := ownCapibox(c)
		if err != nil {
			return nil, err
		}
		seen := asked{}
		out, err := perItem(c, 1, func(i int, _ domain.Item) ([]domain.Item, error) {
			name, err := nameOf(c, "build", i)
			if err != nil {
				return nil, err
			}
			if !seen.first(i, name) {
				return nil, nil
			}
			if c.Check() {
				if _, err := box.Get(c.Ctx(), "build", name); err != nil {
					return nil, err
				}
				return []domain.Item{{"build": name, "changed": true, "action": "build"}}, nil
			}
			noCache, _ := c.Bool("noCache", i)
			if err := box.Act(c.Ctx(), "build", name, "run", map[string]any{"noCache": noCache}, nil); err != nil {
				return nil, err
			}
			c.Audit("capibox.build", name, nil)
			w, err := box.Wait(c.Ctx(), "build", name, "")
			if c.Ctx().Err() != nil {
				stopThere(box, "build", name, nil)
			}
			if err != nil {
				return nil, err
			}
			b := capibox.Build{Error: w.Problem}
			if w.Build != nil {
				b = *w.Build
			}
			if fail, _ := c.Bool("failOnError", i); fail && !w.Works {
				return nil, fmt.Errorf("building %s failed: %s\n%s", name, cmp.Or(b.Error, w.Problem), lastLines(b.Output, 20))
			}
			return []domain.Item{{"build": name, "image": b.Image, "status": b.Status, "imageId": b.ImageID,
				"cached": b.Cached, "steps": b.Steps, "output": lastLines(b.Output, 40), "error": b.Error}}, nil
		})
		return nodes.Main(out), err
	})
}

// --- act on what it runs --------------------------------------------------------------

// What a step may ask of each kind of thing. A stream, a terminal and a
// password are not among them.
var capiboxActs = []struct {
	kind, label string
	does, reads []string
}{
	{"container", "Container", []string{"restart", "stop", "start", "rollback", "exec", "request", "pause", "resume", "signal"}, []string{"wait", "why", "events", "revisions", "visits"}},
	{"job", "Job", []string{"run", "stop"}, []string{"wait", "runs", "events"}},
	{"build", "Build", []string{"run", "stop"}, []string{"wait"}},
	{"domain", "Domain", nil, []string{"check", "why", "events", "logs"}},
	{"volume", "Volume", []string{"write", "remove"}, []string{"files", "read"}},
	{"addresses", "Addresses", []string{"refresh"}, nil},
}

// settling are the actions of a container whose outcome is known only when
// its new copies are ready, or refused.
var settling = []string{"restart", "start", "rollback"}

func capiboxAction() nodes.Node {
	var kinds []nodes.Option
	var said []string
	risks := map[string]nodes.Risk{"remove": nodes.RiskDestructive, "exec": nodes.RiskDestructive}
	for _, k := range capiboxActs {
		kinds = append(kinds, nodes.Option{Value: k.kind, Label: k.label})
		for _, a := range k.reads {
			risks[a] = nodes.RiskRead
		}
		said = append(said, k.kind+": "+strings.Join(append(slices.Clone(k.does), k.reads...), ", "))
	}
	return define(nodes.Descriptor{
		Type: "capibox.action", DisplayName: "Act on the capibox", Category: "infra", Icon: "zap", Risk: nodes.RiskWrite, Check: true,
		RiskBy:      &nodes.RiskBy{Param: "action", Values: risks},
		Description: "Does something with what the capibox runs: restarts a container after a new image is built, goes back to a version, runs a command, reads a file.",
		Credentials: []string{"capibox"}, CredentialOptional: true,
		Params: []nodes.ParamSpec{
			{Name: "kind", Label: "Kind", Type: nodes.TOptions, Options: kinds, Default: "container", NoExpr: true},
			{Name: "name", Label: "Name", Type: nodes.TString, Required: true, Placeholder: "api", Pick: "kind"},
			{Name: "action", Label: "Action", Type: nodes.TString, Required: true, Placeholder: "restart",
				Description: "restart, rollback, stop, start, exec, request, events… (of a container); files, read, write, remove (of a volume)."},
			{Name: "args", Label: "Arguments", Type: nodes.TJSON, Placeholder: `{"revision": 2}`},
			{Name: "wait", Label: "Wait until it works", Type: nodes.TBoolean, Default: true, ShowIf: map[string][]string{"kind": {"container"}, "action": settling},
				Description: "The step ends when every new copy is ready, and fails with the reason when the new version is refused."},
		},
		AgentHints: capiboxHint + `Does one action, once per input item (the same restart, start, stop or rollback asked for by several items is done once): {"kind":"container","name":"api","action":"restart"}; ` +
			`going back: {"kind":"container","name":"api","action":"rollback","args":{"revision":3}}; a command: {"kind":"container","name":"api","action":"exec","args":{"command":["sh","-c","ls /data"]}}; ` +
			`a request from inside: {"action":"request","args":{"path":"/health"}}; a file: {"kind":"volume","name":"site","action":"write","args":{"path":"index.html","content":"…"}}. Actions: ` + strings.Join(said, "; ") + `. Output: the action's answer. ` +
			`After restart, start or rollback of a container it waits until every new copy is ready and adds {state,reason,message,summary}; when the new version is refused (it keeps ending, or is not ready in time) ` +
			`the step fails with the reason and the last lines it wrote, and the version before stays. "wait": false goes on at once instead. ` +
			`To change what a container is (its image, copies, variables), apply its file with files.apply: actions never change fields. To run a job and wait for it, use capibox.job; to build an image, capibox.build.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		box, err := ownCapibox(c)
		if err != nil {
			return nil, err
		}
		kind, _ := c.Raw("kind").(string)
		seen := asked{}
		out, err := perItem(c, 1, func(i int, _ domain.Item) ([]domain.Item, error) {
			name, err := nameOf(c, "name", i)
			if err != nil {
				return nil, fmt.Errorf("set the name of the %s", kind)
			}
			action, err := c.String("action", i)
			if err != nil {
				return nil, err
			}
			if action = strings.ToLower(strings.TrimSpace(action)); action == "" {
				return nil, errors.New("set the action")
			}
			changes, err := mayAct(kind, action)
			if err != nil {
				return nil, err
			}
			var args map[string]any
			if v, err := c.Param("args", i); err == nil && v != nil && v != "" {
				m, ok := v.(map[string]any)
				if !ok {
					return nil, errors.New("arguments are an object, like {\"revision\": 2}")
				}
				args = m
			}
			if kind == "container" && (action == "stop" || slices.Contains(settling, action)) && !seen.first(i, name, action, args) {
				return nil, nil
			}
			if c.Check() {
				if _, err := box.Get(c.Ctx(), kind, name); err != nil {
					return nil, err
				}
				return []domain.Item{{"kind": kind, "name": name, "action": action, "changed": changes}}, nil
			}
			item := domain.Item{"kind": kind, "name": name, "action": action}
			var res any
			if err := box.Act(c.Ctx(), kind, name, action, args, &res); err != nil {
				return nil, err
			}
			if changes { // a step that looks every minute would fill the activity
				c.Audit("capibox."+kind+"."+action, name, nil)
			}
			if m, ok := res.(map[string]any); ok {
				for k, x := range m {
					item[k] = x
				}
			} else if res != nil {
				item["result"] = res
			}
			if wait, _ := c.Bool("wait", i); wait && kind == "container" && slices.Contains(settling, action) {
				w, err := box.Wait(c.Ctx(), kind, name, "")
				if err != nil {
					return nil, err
				}
				if !w.Works {
					return nil, errors.New(cmp.Or(w.Problem, w.Message, w.Summary))
				}
				tell(item, capibox.Status{State: w.State, Reason: w.Reason, Message: w.Message, Summary: w.Summary})
			}
			return []domain.Item{item}, nil
		})
		return nodes.Main(out), err
	})
}

// mayAct refuses what a step cannot do, and says whether the action changes
// anything.
func mayAct(kind, action string) (changes bool, err error) {
	for _, k := range capiboxActs {
		if k.kind != kind {
			continue
		}
		if slices.Contains(k.does, action) {
			return true, nil
		}
		if !slices.Contains(k.reads, action) {
			return false, fmt.Errorf("a step has no action %q of a %s: it has %s", action, kind, strings.Join(append(slices.Clone(k.does), k.reads...), ", "))
		}
		return false, nil
	}
	return false, fmt.Errorf("a step does nothing with a %q of the capibox", kind)
}
