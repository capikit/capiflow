# AGENTS.md

For everyone who changes the code of **capiflow**, people and AI agents. Read this first, then
[docs/development.md](docs/development.md), which says how each thing is done. A change that alters
a rule, a command or where something is corrects this file in the same pull request.

## What capiflow is

One program on a server that runs workflows and serves what people need around them: tables that keep
data, apps made of blocks, rooms where people and AI agents talk, connections to other services, and
an assistant that builds all of it from a request in plain words. People use it with the panel in the
browser, the command `capiflow`, YAML files, the REST API, or an AI agent connected to `/api/v1/mcp`.

It is one of a family. Each works alone, and each completes the others:

- **capiops** looks after many servers over SSH, from your own computer.
- **capibox** runs the containers of one server.
- **capiflow** runs workflows, and asks a capibox for what needs a container.

capiflow has no container engine, no domains to other programs, no firewall. A workflow reaches a
capibox through a connection of its workspace, and the whole server may be linked to one. What only
a container needs belongs to capibox.

## How work is done

- Code, comments, messages, docs and commits are in **plain, short English**: concrete words, no
  jargon, no selling. Talk to the person you work with in their own language.
- The request says what is wanted; you find how. Ask only what is a real decision: the direction of
  the product, or what cannot be undone.
- Small steps that work, each with its tests and its docs. Nothing is left half done or for later.
- Try a change on a scratch server, never on one that somebody uses.
- Only [Bun](https://bun.sh), never node, npm or npx. No command that deletes files in the Makefile.

## Rules

What is the same in every tool of the family is in [the standard of capikit](https://github.com/capikit/.github/blob/main/STANDARD.md):
the commands, the files, the API, the panel, the languages, the mascot, what never goes in a public
repository, tests and releases. Read it once. Here is what is particular to capiflow, or easy to forget:

- **Nothing goes straight to `main`**: a short branch, a pull request, and CI passes before the merge.
  Before 1.0.0 a commit has no `!` and no `BREAKING CHANGE:`.
- **One way in: the REST API.** The panel, the command, the files, the manifests folder, the assistant
  and `/api/v1/mcp` go through `/api/v1` or the same services behind it. Every route has its entry in
  `internal/api/reference.go`.
- **What servers keep stays good.** The schema is a series of migrations in Go, for SQLite, Postgres
  and MySQL. One that was released is never edited: a change is a new file that keeps the data.
  Settings, files, stored workflows and what the API answers keep working too. When that is not
  possible, ask first.
- **Every change has tests**, and `make cover` checks the 85% and `.coverage-baseline`.
- **Every change is reviewed for security** with [this list](docs/development.md#security-review), and
  the pull request says what was looked at. What is loaded belongs to the workspace, input has a
  limit, connections to addresses that people choose go through `netguard`.
- **Nothing private anywhere**: code, tests, docs, commits, messages.
  `go run github.com/capikit/checks/cmd/check-private` looks.
- **Every text of the panel goes through `t()`**, with the three languages in
  `internal/ui/web/src/lib/i18n`. Its components are those of `.claude/skills/shadcn-svelte`.
- **The docs move with the code**: `docs/guide` (the assistant answers from it), `README.md` in its
  three languages, the other pages of `docs/`, the help of the commands, `capiflow explain`,
  `deploy/config.example.yaml` and the pictures of a screen that changed. Pictures come from a scratch
  server with made-up data.
- **A product's own API is a module** (`modules/`, installed by who wants it). Only open protocols and
  stable systems are built in, so that the program does not grow with each product. The official
  modules have their own signed list, apart from the releases.
- **One binary that needs nothing else**, with the panel inside. What is missing on a computer, such as
  a capibox or Docker, turns one feature off and says so.
- **The server never makes or writes its master key.** It reads it from `CAPIFLOW_MASTER_KEY`,
  `CAPIFLOW_MASTER_KEY_FILE` or `--master-key-file`, and does not start without one. Only
  `capiflow local install` makes one, once, and hands it to systemd, encrypted for that machine.
- **An AI provider is reached only by its official way**: its public API, or its own command line.

## Commands

| To | Run |
|---|---|
| build everything | `make build`: the panel, then `dist/capiflow` |
| build only the program | `make backend` |
| start a scratch server on port 7272 | `CAPIFLOW_DATA_DIR=$(mktemp -d) CAPIFLOW_MASTER_KEY=$(dist/capiflow local keygen) dist/capiflow local run` |
| see the panel change as you write | `make dev-web`, beside that server |
| test the program | `go test ./...` |
| check the coverage rule | `make cover` |
| test what runs at the same time | `make race` |
| test the panel | `cd internal/ui/web && bun run check && bun test src` |
| test the panel in a browser | `make e2e` (once: `cd internal/ui/web && bun run playwright install chromium`) |
| run all that CI runs | `scripts/battery.sh OUT` |
| measure the assistant, with a real model | `capiflow assistant check scenarios/*.yaml` |
| note a changed module | `make modules` |
| build the files of a release | `make web release` |
| sign, with the release key | `make sign-modules`, then `make sign-release VERSION=v1.2.3` |

## Where things are

| Folder | What it has |
|---|---|
| `internal/cli` | the root command, and `capiflow local`: the server of this machine |
| `internal/ctl` | the commands that act on a server, through the API |
| `internal/config` | the settings; all of them are in `schema.go` |
| `internal/app`, `rolelink` | puts the server together, starts it and stops it; the roles that run in processes of their own |
| `internal/api`, `eventbus` | the REST API, signing in, webhooks, `/api/v1/mcp`; what the panel hears live |
| `internal/domain` | the things capiflow knows and their rules, without input or output |
| `internal/store` | the database: a file for each table; the schema is in `migrations/` |
| `internal/engine` | runs workflows: the queue, the workers, loops, pauses, stopping |
| `internal/nodes` | the steps: `core/` (logic, data, triggers), `native/` (services) |
| `internal/script` | JavaScript in the fields of a step and in the step Code |
| `internal/scheduler` | what starts workflows: schedules, webhooks, forms, polling |
| `internal/modules`, `modules/` | steps that are installed; the official ones, outside the binary |
| `internal/agent`, `mdpage` | the assistant: its tools, modes and instructions; the pages of the sites it writes |
| `internal/providers` | the AI providers of each workspace, and what the AI steps ask them |
| `internal/room` | rooms, where people and AI agents talk |
| `internal/userdata`, `sheet` | the tables of the workspaces; spreadsheets saved as text |
| `internal/media` | the pictures of the apps |
| `internal/sites` | the addresses that apps have of their own, and their HTTPS |
| `internal/capibox`, `serverbox` | the client of a capibox; the one the whole server is linked to |
| `internal/manifest`, `changes` | workflows, tables and apps as YAML: read, write, compare, explain; what differs between two files |
| `internal/autodeploy` | the manifests folder |
| `internal/oauthconn`, `mailbox`, `gitevent` | connections that sign in; mail; what git hosts send |
| `internal/crypto` | whose the sealed secrets are, and where the master key comes from |
| `github.com/capikit/…` | what the tools share, each in a repository of its own: `release` (with `autoupdate` and `signing`), `auth` (passwords and keys), `vault` (sealed secrets), `netguard` (the way out), `containers` (the client of the engine that runs them), `wallcron` (schedules), `assistant` (the loop of a turn, summaries, the MCP server of the command-line tools, and the models in `llm`), `checks` (the commands of CI) |
| `internal/backup`, `update` | copies of the whole server; whose releases these are (`release` finds and installs them) |
| `internal/service`, `deploy/` | the systemd service; `install.sh` and the example of settings |
| `internal/ui/web` | the panel; its browser tests are in `e2e/` |
| `docs/guide` | the pages for people; they are inside the program (`docs/guide.go`) |
| `scenarios/`, `brand/` | requests that measure the assistant; the pictures of the mascot |
| `tools/release`, `tools/modules` | makes the key and signs what is published, over `signing` of [release](https://github.com/capikit/release); packs the official modules |
| `scripts/`, `.github/` | what the Makefile and CI run |

## Read next

- [docs/development.md](docs/development.md): how each thing above is done.
- [docs/internals.md](docs/internals.md): how the parts fit, from a trigger to the end of a run.
- [docs/README.md](docs/README.md): the index, with the pages about steps, modules and the assistant.
