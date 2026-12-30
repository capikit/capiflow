# Steps

How to add a step, or a type of connection, to capiflow itself. What the steps do for people is in [the guide](guide/steps.md).

## In the program, or in a module?

Go through these in order:

1. capiflow needs it to work, or it reaches what only the server has: the tables, other workflows, a run that waits. It goes in the program.
2. It speaks an open protocol, or with a system that keeps its way of talking for years: SSH, e-mail, PostgreSQL, Redis. It goes in the program too.
3. It uses the API of one product, which changes when its owner decides. It is a [module](modules.md), so a correction does not wait for a version of capiflow.

## What a step is

A step takes items and gives items. An item is a JSON object, and the step describes itself, so that nothing else has to know it (`internal/nodes/nodes.go`):

```go
type Node interface {
	Descriptor() Descriptor            // what the panel draws and the assistant reads
	Execute(c Context) (Result, error) // items in, items for each output out
}
```

Those about logic, data and what starts a workflow are in `internal/nodes/core`, and those that talk to something else in `internal/nodes/native`. The engine treats all of them, and the steps of modules, the same way.

## Write one

This step finds the addresses of a name in the DNS:

```go
func dnsLookup() nodes.Node {
	return define(nodes.Descriptor{
		Type: "dns.lookup", DisplayName: "Find the addresses of a name", Category: "infra", Icon: "globe", Risk: nodes.RiskRead,
		Description: "Asks the DNS where a name leads to.",
		Params: []nodes.ParamSpec{
			{Name: "name", Label: "Name", Type: nodes.TString, Required: true, Placeholder: "shop.example.com"},
			concurrencyParam(),
		},
		AgentHints: `Output: {"name", "addresses": ["192.0.2.10"]}. It fails when the name does not exist.`,
	}, func(c nodes.Context) (nodes.Result, error) {
		out, err := perItem(c, intParam(c, "concurrency", 1), func(i int, _ domain.Item) ([]domain.Item, error) {
			name, err := c.String("name", i)
			if err != nil {
				return nil, err
			}
			found, err := net.DefaultResolver.LookupHost(c.Ctx(), name)
			if err != nil {
				return nil, fmt.Errorf("no address for %q: %w", name, err)
			}
			return []domain.Item{{"name": name, "addresses": found}}, nil
		})
		return nodes.Main(out), err
	})
}
```

To finish it:

1. Add it to `All()`, in `base.go` of its folder.
2. Write its words in Portuguese and Spanish in `internal/ui/web/src/lib/i18n/nodes.json`: name, description, labels, help and choices.
3. A new icon goes in `internal/ui/web/src/lib/node-meta.ts`. The logo of a product is `Brand`, imported in `brands.ts`.
4. Add it to [the guide](guide/steps.md).
5. Test what it does without the real system: `internal/nodes/native/base_test.go` and its neighbors show how.

The tests fail while a word, a logo or the line in the guide is missing. The assistant, the files, `/api/v1/mcp` and `capiflow explain` know the step from its description, and need nothing more.

## What the description says

| Field | Meaning |
|---|---|
| `Type` | Its name in files, `family.action`. It never changes, because workflows that people saved use it |
| `Category` | Where the panel shows it: `trigger`, `logic`, `data`, `http`, `ai`, `communication` or `infra` |
| `Product` | The product it talks to, when it is about one. The panel puts all the steps of a product together |
| `Risk` | `read`, `write` or `destructive`. It decides when the assistant asks before running it, so say the truth: what changes something outside is at least `write` |
| `RiskBy` | The risk of each value of a setting, when it depends on one: `list` reads, `remove` destroys |
| `Params` | Its settings: see below |
| `Inputs`, `Outputs` | The names of its ports, when it has others than `main`. `DynamicOutputs` makes one output for each entry of a list, such as the categories of `ai.classify` |
| `Credentials` | The types of connection it takes. `CredentialOptional` when it works without one too |
| `AgentHints` | How to use it and an example, only for AI models. Small models depend on it, so write what comes out and what goes wrong |

A setting (`ParamSpec`) has a type: `string`, `number`, `boolean`, `options`, `json`, `code`, `collection` (a list of objects, described by `Fields`), `keyvalue`, `workflow` or `table`.

- `ShowIf` shows it only under some choices of another setting. Written alone in a file, it makes that choice: `cron` alone sets `mode: cron`.
- `Advanced` puts it under **Advanced**, closed. It has to work as it is, so it is not required, or has a default.
- `Secret` is for a value that nobody may read again: a password field in the panel, and `••••••••` in every way of reading. A connection is better, whenever there is one.
- `NoExpr` keeps `{{ }}` as plain text.
- `Pick` makes the panel offer the names there are, such as the jobs of a capibox.

## Rules

- **Time**: use `c.Ctx()` in every call, so that a limit of time and the button Stop work.
- **The way out**: connect with `c.Dial` or with a client of `internal/netguard`, never directly. The address may have come from anybody.
- **Items**: `perItem` runs the function for each item, keeps the order, and leaves an error on its own item when the step is set to go on. A step that makes its list in another way calls `nodes.From(c, out, in...)`, so that `$("Another step").item` still finds where each item came from.
- **Pairs and addresses**: read a `keyvalue` with `nodes.Pairs`, and add to an address with `nodes.QueryOf`, which leaves what the person wrote as it is.
- **Errors** say what happened and what to do. People read them, and so does the assistant.
- **Changes** outside capiflow are written with `c.Audit(action, target, details)`. What changed nothing writes nothing.
- **Running again** should be harmless: look at what is there, change only what is different, and answer `changed` and `action`.
- **Files** go inside items as `{"fileName", "mimeType", "size", "data"}`, with `data` in Base64, up to 25 MB. Use `core.NewFile` and `core.ReadFile`, so that every step agrees.

## Check runs

In a check run nothing outside changes. A step that only reads runs as usual. One that changes something and can say what sets `Check: true`. When `c.Check()` is true it does nothing, and gives the items it would give, each with `changed` and `action`. Without `Check` the step is skipped, and its input goes on.

## Steps that steer the run

Some steps in `core` need the engine itself, which they reach with `c.(nodes.Flow)`:

| Call | What it does |
|---|---|
| `RunBranch` | Runs the steps of one of its outputs, named in `BranchOutputs`: the loop does it for each batch |
| `Suspend` | Pauses until a date, a call or the answer of a person |
| `Respond` | Answers the request that started the run |
| `Links` | The addresses where the pause is answered |

A step that only steers sets `Resumes`. After a restart it is entered again, and the engine repeats the answers it had already given. So it does everything through the engine, always in the same order, and nothing of its own that would happen twice.

## Where a step runs

The steps that only compute run in a process of their own, the worker. A new one that uses nothing but its settings, its items, its connection and the log can go in the list `portable` of `internal/engine/remote.go`. All the others run in the server.

## The steps of AI

They are in `ai_*.go`, and must work with a small model on somebody's own computer:

- The prompt is short, and a long text is cut or read in parts.
- When the answer has to be JSON, they send a schema, read the answer with patience (`ai_kit.go`), check it, and ask once more with the reason when it is wrong.
- What still does not fit goes to an output of its own, or stops the step with what the model said.

`CAPIFLOW_TEST_LLM_URL` and `CAPIFLOW_TEST_LLM_MODEL` run them against a real model.

## The steps of SSH

`ssh.file`, `ssh.package`, `ssh.service` and the like bring a server to a state (`sshmodules.go`). Each has its settings, a function that checks them, and a small program in POSIX shell, which goes through the standard input of the connection and never in a command line. The program calls `change` when something is different, `note` for a detail, and `run` before what changes something, which a check run skips. The tests run it in a shell of this computer, with tools made up for that.

## Types of connection

A type of connection (`CredentialType`, in `Credentials()`) has fields like the settings of a step, and `Secret` has the names of those that are never shown again. The values are sealed, and a step gets them with `c.Credential()`, only while it runs. `CanTry`, in `trying.go`, says which ones have the button **Test**: the server opens the connection, and sends and changes nothing. With `OAuth`, the person signs in to the service in the browser.

## A step that goes away

People have it in workflows, which must still open, export and delete. Take it out of the code, and put its type in `internal/nodes/retired.go` with the one that does the same now. The step then fails when it runs, and publishing is refused, both with that name in the message.
