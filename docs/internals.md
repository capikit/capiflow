# Internals

How the parts of capiflow fit, from a trigger to the end of a run. It is for who changes the code; [AGENTS.md](../AGENTS.md) says in which folder each thing is.

```text
  capiflow (the command)   panel   manifests folder   AI agents (/api/v1/mcp)
              \              |            |              /
               `-------------+--- REST API ------------'        internal/api
                                    |
   schedules, webhooks,             v
   forms, apps, people  ------>  engine  <------  assistant     internal/engine
                                    |                           internal/agent
                                  steps                         internal/nodes
           .------------.-----------+-----------.------------.
      expressions     tables      network     capibox     AI models
       (script)     (userdata)   (netguard)   (capibox)     (llm)
```

It is one program. `internal/app` puts the parts together (`New`), starts them and stops them (`Run`). A part that needs another declares a small interface of what it asks (`engine.Store`, `agent.Store`), and `internal/domain`, which knows the rules, reads and writes nothing.

## From a trigger to the end of a run

What happens when a customer sends a form that starts a workflow:

1. `internal/api` receives the answers and finds the workflow by the address of the form. `internal/scheduler` keeps those addresses, and also starts what runs on a schedule and what looks for news, such as a feed or a mailbox. Only a workflow that is published and active starts by itself. A test in the editor runs the draft.
2. `Engine.Submit` writes the run in the database as `queued`, with a copy of the graph it will follow. From then on it is not lost, even if the server stops, and a change of the workflow does not touch it.
3. When one of the places for runs is free (`--workers`, 8 by default), the engine starts it in a goroutine of its own.
4. A step starts when all that leads to it has ended (`runScope`), so separate branches run at the same time. A step that no item reaches is skipped.
5. The step gets a `nodes.Context`: the items, its settings with every `{{ }}` worked out for each item, its connection already opened, and ways to reach what it needs. It gives items back, for each of its outputs.
6. Each change of state goes to `internal/eventbus`, and from there to the screens that are open.
7. At the end the run is saved with what each step received and gave, up to 200 items of each. When it failed, the workflow chosen for failures starts.

The engine follows the graph as it was published. There is no AI in it, except in a step that calls a model.

## Workflows, drafts and versions

A workflow has a draft, which people and the assistant change, and versions, which run. Publishing makes a version.

- The draft changes through a list of operations (`domain.ApplyPatch`): add a step, connect two, change a setting. The editor and the assistant send the same ones, so there is one place that checks them.
- A graph has no cycles. A loop is a step (`core.loop`) that runs the steps of one of its outputs itself, once for each batch (`Flow.RunBranch`).
- Nobody has to place steps. `domain/layout.go` puts them from left to right, and a step added between two others makes room for itself. What a person placed by hand stays.
- Publishing is refused, with the reason, when a step misses a setting or a connection, or when another workflow already answers at the same address.
- `internal/manifest` writes a workflow, a table or an app as a file, and reads it back. `capiflow apply`, the manifests folder, `/api/v1/mcp` and the step `files.apply` all use it.

## Runs that wait

A run can wait for a date, for a call or for the answer of a person (`Flow.Suspend`). While it waits it gives its place to others, and its limit of time stops counting.

From its first pause on, what each step gave is also written in the table `paused_steps` (`engine/kept.go`). When the server is back, the run goes over what was kept, and goes on from where it was, with the same links and the same deadline. A step that the server cut in the middle runs again only when it changes nothing. If it changes something it fails and says so, because nobody knows whether it did its work.

The other runs that were under way when a server died are marked as failed. When it is stopped the normal way, it waits for them first: see [Stopping](#stopping-restarting-updating).

## Expressions and code

`internal/script` runs JavaScript inside the program: the text between `{{ }}` and the step Code. A script has no files, no network and no other program, a limit of time and a limit of memory. `$("Step").item` finds the item of an earlier step that this one came from; `engine/origin.go` follows them.

Code in another language runs in a container that is removed at the end. The first of these that exists is used (`engine.RunLanguage`):

1. the capibox of the connection that the step was given, or the only one of the workspace;
2. the capibox that the whole server is linked to;
3. Docker, on this computer (`docker_host`).

With none of them the step fails and says what is missing. JavaScript always works.

## The three processes

The server starts two more processes of the same program when it is told to (`roles.*`), so that something heavy does not take the panel down with it. They talk through a socket in the data folder (`internal/rolelink`), and get neither the master key nor the database.

- **worker** (on by default) runs the steps that only compute: those that shape data, JavaScript, and calls to addresses on the internet. The list is `portable`, in `engine/remote.go`. It has a limit of memory, and starts again when it goes over it.
- **assistant** (off by default) talks to the model. The tools, the approvals and what is saved stay in the server.

When one of them is away, the server does the work itself. The exception is a step that was running when the worker died: it is never repeated in the server.

## A capibox

capiflow has no containers of its own. `internal/capibox` asks for them, through the API of a capibox and with a key made there, in two ways that never mix:

- **A connection of a workspace** (type `capibox`). The steps `capibox.*`, `git.fetch` and `files.apply` use it, and so does the code of its workflows. A person of the workspace makes it, with a key that opens only what they may use.
- **The link of the server** (`internal/serverbox`), made by an administrator in Settings. It runs the code of the workspaces that have no capibox. When capiflow is itself a container there, it also gives the apps their addresses. No step can use it.

## Tables and apps

The rows that people keep are apart from the database of capiflow: `internal/userdata` has one SQLite file for each workspace, with the definitions of its tables inside. It has a single writer, and queries give at most 1,000 rows.

An app is a record: pages, sections and blocks, each block tied to a table or to a workflow. Nobody writes HTML or CSS, and `App.Normalize` lets through only colors, addresses and sizes. What a visitor gets is only what the page draws (`api/app_visitor.go`). The names of tables, the conditions and the workflow behind a button stay on the server, which looks at them again when the visitor asks for a block by its id.

Every app is at `/apps/<id>`. One with an address of its own is also there (`internal/sites`), on every port that capiflow listens on. At that address there is only the app: no panel and no API of anything else. The HTTPS comes from one of three:

- capiflow itself, with `acme.enabled` and the ports 80 and 443 (`sites/certs.go`, with the library certmagic);
- the capibox that capiflow is a container of (`serverbox/front.go`), where it makes a domain for each address;
- whatever stands in front of the server, such as a proxy.

## The assistant

It works through the same services as the panel, as the person who talks to it, and never with more rights. [The AI assistant](agent.md) says how a turn goes, what its tools are and how it is measured.

An agent from outside, at `/api/v1/mcp`, has tools too (`api/mcp_handlers.go`). Each one calls the REST API, inside the process, with the key of that agent. The key is made in Settings, or comes from signing in through the browser (`api/mcp_oauth.go`): then it is for one workspace, and lasts an hour until it is renewed.

## Who may do what

- **Signing in** (`kit/auth`): passwords are kept as argon2id. Sessions and API keys are random, and only their hash is kept. A key is for the API, for AI agents or for both, and may be only for reading.
- **Roles**: `domain.Role.Can` has the table of viewer, editor, admin and owner. A route under `/workspaces/{ws}` first checks that the person is a member, and then loads what is asked within that workspace, so the id of another one is not found.
- **Without a person**: the manifests folder acts as the owner of the workspace. The step `files.apply` acts as who published the workflow, with the role that person has now. Both go through the API, inside the process, and the activity log says which way it was.
- **The way out** (`kit/netguard`): a connection to an address that a person chose is checked by the address it resolves to, at the moment of connecting. The server itself and private networks are refused, unless the settings open them. The link of the server is not checked, because an administrator gave it.
- **What a workflow answers** to a call cannot act as the person who opens it: a page goes with a policy (`sandbox`) that gives it an origin of its own, and without the headers that could change that (`api/answer_headers.go`).

## Secrets and the master key

`internal/crypto`, over `kit/vault`, seals values with AES-256-GCM: the connections, the keys of AI providers, the private keys of certificates. Each workspace has a data key, kept in the database, sealed by the master key. The master key is only in memory: it comes from the environment or from a file, and a service gets it from systemd, which keeps it encrypted for that machine.

Changing the master key seals the data keys again, and touches no secret. A sealed value carries its workspace, so it does not open in another. The server does not start with a wrong key.

A step gets the values of its connection while it runs, and nothing else reads them. The API, the files, the assistant and the logs show `••••••••`.

## What is kept, and where

Everything is in the data folder: `/opt/capiflow/data` on a server.

| Where | What |
|---|---|
| `capiflow.db` | The database: people, workflows, runs, apps, conversations. Postgres or MySQL can take its place |
| `userdata` | The tables of each workspace, one file for each |
| `media` | The pictures of the apps |
| `modules` | The modules installed, and the signed list of the official ones |
| `acme` | Certificates and their keys, sealed |
| `backups`, `manifests` | Backups, and the folder that the server applies |
| `run`, `update` | The sockets of the other processes, and the version asked for in an update |
| `ctl.yaml` | A key of an administrator, for the command on the server itself |

`internal/store` has a file for each table of the database, with its queries. SQLite takes one writer at a time, so writes go through one connection and reads through others, and a page that is being read does not wait for a write.

A backup (`internal/backup`) copies the database, the tables, the pictures, the modules and the certificates, without stopping the server. It never has the master key, and a Postgres or MySQL is copied with its own tools. What a capibox keeps is copied there.

## Stopping, restarting, updating

When it is asked to stop, the server starts nothing new and waits for the runs and the answers of the assistant under way (`engine/drain.go`), for 10 minutes at most, while it goes on answering. What arrives meanwhile is written down as `queued` and runs when it is back. A run that waits for a person is not waited for. The ports belong to systemd (`capiflow.socket`), so a visitor who arrives in between waits, and is not refused.

An update (`autoupdate` and `release` of [kit](https://github.com/capikit/kit)) begins with a backup. The server cannot replace its own program: it writes the version it wants in a file, and a unit that runs as root downloads it, checks the signature and the sum, replaces the program and restarts it. When the new version does not answer in two minutes, the one before comes back.

A copy of a server can be started with `--paused`, to look at a backup: nothing starts by itself, so it does not do the work of the real one twice.

## The panel

It is a Svelte application in `internal/ui/web`, built as plain files that go inside the binary. It has no way in of its own: all it knows comes from `/api/v1`, and the form of each step comes from the description of the step. [Development](development.md#the-panel) says how to change it.
