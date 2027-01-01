# Development

How to change capiflow: build it, try it, test it, and deliver it. The rules are in [AGENTS.md](../AGENTS.md), and how the parts fit is in [Internals](internals.md).

## Set up

You need Linux, Git, [Go](https://go.dev/dl/) (the version is in `go.mod`) and [Bun](https://bun.sh). This builds the panel and the program, and starts a server only for you, with a folder and a key of its own:

```bash
make build
mkdir -p /tmp/flow
dist/capiflow local keygen > /tmp/flow/key
CAPIFLOW_DATA_DIR=/tmp/flow/data CAPIFLOW_MASTER_KEY_FILE=/tmp/flow/key dist/capiflow local run
```

Open `http://127.0.0.1:7272` and create your account. The assistant needs an AI provider, which you add in Settings > Workspace.

In another terminal, give the command a file of settings of its own, so that it never touches the servers you use:

```bash
export CAPIFLOW_CTL_CONFIG=/tmp/flow/ctl.yaml
dist/capiflow login http://127.0.0.1:7272
dist/capiflow status
```

- `make backend` builds only the program, and `make dev-web` shows the panel on port 5173 and changes it as you write, beside the server on 7272.
- A workflow does not reach your own computer or its network, as on any server. To try one against a program there, such as a local AI model, start the server with `CAPIFLOW_OUTBOUND_ALLOW=127.0.0.1/32`.
- What needs a container needs a capibox. Start one the same way from its own repository, and make a connection to it.

## Where a change goes

| To add | Write |
|---|---|
| A step, or a type of connection | [Steps](nodes.md) |
| The steps of a product with an API of its own | A [module](modules.md), which is not part of the program |
| A tool of the assistant | [The AI assistant](agent.md#adding-a-tool) |
| A block of an app, or a setting of one | Its rules and `AppGuide` in `internal/domain/app.go`, what a visitor gets (`drawnFrom` in `internal/api/app_visitor.go`), and how it looks in `src/lib/apps` of the panel |
| A route of the API | The handler in `internal/api`, and its entry in `reference.go` with the access it needs |
| A command | `internal/ctl` when it acts on a server, `internal/cli` when it is about this machine; with an example in its help |
| A setting | `internal/config/schema.go`, then `go run . local config example > deploy/config.example.yaml` |
| A table or a column | A new [migration](#the-database), and the type of the row in `internal/store` |
| How a release is found, checked, installed or signed | [release](https://github.com/capikit/release), which other tools of the family use too. `internal/update` only says whose releases they are |
| A screen | `internal/ui/web/src/routes`, its texts in three languages, and a line in `e2e/phone-targets.spec.ts` |
| A message that people see | English in the code. When the panel shows it, its words in `said.json` |

Go code follows `gofmt` and `go vet`. An error says what happened and what to do, `domain.Invalid` names the field that is wrong, and a comment says why, not what. `internal/domain` reads and writes nothing.

## Tests

A fix comes with a test that fails without it. A feature comes with tests of its rules, one that goes through the API, and one in a browser when it has a screen.

| Command | What it runs |
|---|---|
| `go test ./...` | The tests in Go |
| `make cover` | The same, and the rule: tests run 85% of the statements that the branch adds or edits, and the total stays above `.coverage-baseline` |
| `make race` | What runs at the same time, with the race detector |
| `make e2e` | The panel in a browser, on a server made for it |
| `cd internal/ui/web && bun run check && bun test src` | The types and the unit tests of the panel |
| `scripts/battery.sh OUT` | All that CI runs, side by side, and what failed at the end |

- `make cover` compares with `origin/main`, so fetch it first, and names each line that no test runs. When the total grows, raise `.coverage-baseline` with the number that CI printed.
- `scripts/battery.sh OUT go web` runs only some parts: `panel`, `vet`, `go`, `web`, `e2e`, `cover`, `leaks`, `race`, `databases` and `release`. It uses the whole machine, so put `nice` before it.
- The browser of `make e2e` is installed once: `cd internal/ui/web && bun run playwright install chromium`. The tests are in `e2e/`, and run on a desktop (1280 px) and on a phone (390 px).
- No test calls a real service. `internal/capibox/capiboxtest` answers as a capibox, the assistant talks to a scripted model (`setup` in `agent_test.go`), and every step of the official modules runs against canned answers.
- A package whose tests reach a server on this computer through the guard calls `netguard.AllowLoopbackForTests()`.
- `internal/api/foreign_ids_test.go` asks each route for things of another workspace. A route with a new kind of thing fails there until the test knows how to make one.
- These run only when you name something real to use: `CAPIFLOW_TEST_DOCKER_IMAGE` (an image that is already here), `CAPIFLOW_TEST_LLM_URL` with `CAPIFLOW_TEST_LLM_MODEL` (an AI model), and `MONGODB_TEST_URI`.
- `capiflow assistant check scenarios/*.yaml` measures the assistant with a real model. Run it on a scratch server before a release that changes the assistant: see [Measuring the assistant](agent.md#measuring-the-assistant-scenarios).

## The database

The tables are made by migrations in `internal/store/migrations`, one file for each change, named after its time and what it does: `20270105101500_alter_apps_add_note.go`. The server runs the new ones when it starts, and `capiflow local migrate status` lists them.

- A migration that was released is never edited. A change is a new file, and it keeps the data that servers already have.
- Each file has its own copy of the tables it makes, which never changes. The types in `internal/store` change with the code, and `schema_test.go` fails when the two do not agree.
- The same file serves SQLite, Postgres and MySQL. `scripts/test-databases.sh` tries them all, with Docker.
- Migrations only add, so the version before still works with the database after an update that went back.
- What belongs to a workspace goes when the workspace is deleted: `workspace_delete_test.go` fails until a new table is there.

## The panel

It is in `internal/ui/web`: Svelte 5, Tailwind and shadcn-svelte, whose rules are in the folder that [AGENTS.md](../AGENTS.md) names. Pages are in `src/routes`, and what they share is in `src/lib`.

- Use the components there are, in `src/lib/components`: `OptionSelect` for a choice, `Tip` for a hint, `TimePicker`, `SchedulePicker`, and `confirmAction` and `askText` for questions. Never the plain ones of the browser.
- What opens over a page is a centered `Dialog`, which fills the screen on a phone. Nothing slides in from the side, except the menu of the phone and the assistant, which leaves the page in view.
- Colors come from the tokens in `src/routes/layout.css`, never written by hand: gray graphite, one caramel accent, and green only for what worked. Orange, rose and violet tell workflows, data and apps apart, and blue is only for what the AI is doing. Dark is the default, and light is as good.
- Things open and move in 220 to 380 ms, as an answer to what the person did. Lists do not move by themselves.
- Every text goes through `t()`, in English, Portuguese and Spanish: `dict.ts` for the panel, `nodes.json` for the steps and their settings, `said.json` for what the server answers. It says what happens in the words of who uses it.
- An editor that saves uses `SaveControl` and `guardUnsaved`, so that saving works the same everywhere and nobody loses what they wrote.
- Whatever a right click or a long press opens is also in a button or in the menu of the row.

### Check a screen

Use each screen you changed, do not only look at it, at 1280 px and at 390 px, in the light and in the dark theme:

- Everything can be reached and tapped. A target has 40 px, and none is under the bar at the bottom or the keyboard.
- Dialogs and menus fit, scroll inside when they are long, and can be closed.
- The page never scrolls sideways. A wide table scrolls in its own box, or becomes a list.
- Long names wrap or are shortened, and no text covers another.
- The task of the screen can be done from beginning to end on the phone.

A screen that does not work on a phone is a bug, and is corrected in the same pull request.

## Pictures

The pictures of the pages show a made-up shop, on a server that the script starts and stops by itself. Take a picture again when its screen changes. After `make build`, in `internal/ui/web`:

```bash
CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/shots.mjs                # the README, in docs/images
CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/guide.mjs                # the user guide, in static/guide
CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/guide.mjs pt-BR canvas   # one picture, in one language
```

A picture of the guide exists in each language of the panel, and goes inside the program, so it is small and shows only what words do not explain. The page names the one in English.

The logo, the icons and the poses of the capybara are made from the files in [brand/](../brand/README.md) by a script, and are never drawn again. Before a picture comes in:

1. Look at it at full size and at the smallest size it is shown, beside the ones it goes with: 16 and 32 px for the icon of the page, 28 px for the mark at the top, about 120 px for a pose.
2. On the capybara, the mouth is inside the lower part of the snout, under the nostril, and never on the cheek. The eyes have the same size, the ears are small and round, and the paws and toes are the right number.
3. It reads as a capybara, with a long and blunt snout, and not as a bear or a dog.
4. There is no text or mark in it, the background is clean, and nothing private shows.
5. It is seen beside the one it replaces, and approved.

One that fails is made again as a picture, or left out.

## The docs

[The user guide](guide/README.md) is for who uses capiflow, and many of them never wrote a line of code. It goes inside the program: the assistant answers from it, and makes sites with it in any language. So a wrong line there is repeated to people as a fact. The other pages of `docs/` are for who changes the code. A change corrects both in the same pull request.

- One page for each subject, in the order of the index. After the title, a line or two say what the page is for.
- Short sentences and common words. A word that people may meet again is explained in `words.md`, and is in `terms.json` when a translator must always write it the same way.
- Bold is only for names on the screen, exactly as the panel writes them in English. After you change one, run `bun scripts/guide-names.ts` in `internal/ui/web`, which finds them in the other languages.
- Examples are about Harbor Coffee, a made-up shop, with Ana Lima and Bruno Reis, at `example.com`. They work as they are: a file in a page can be applied.
- A block of code says what it has: `yaml` for a workflow, a table or an app, `yaml part` for a piece of one, `yaml config` for the settings, `yaml module`, `yaml capibox` for files of a capibox, `text output` for what a program prints.
- A page has at most three notes (`[!TIP]`, `[!NOTE]`, `[!WARNING]`), and a warning is for what loses something or opens it to others.

`README.md` has three languages, English, Portuguese and Spanish, changed together. The examples, the commands and the links are the same in each: `internal/cli/readme_test.go` checks it.

`internal/cli/guide_test.go` checks the links, the commands, the steps, the settings, the examples and the size of the guide, `guideNames.test.ts` the names in bold, and `doc_commands_test.go` the commands that any page mentions. `deploy_from_git_test.go` does what one of the pages says, from beginning to end.

## Security review

Who writes a change reviews it with this list before the pull request, and says there what was looked at. A new way in, a new kind of access or a change to signing in gets a second look at the whole.

What could leak, in the code, the tests, the docs and the messages of the commits:

- [ ] No key, token or password, not even one for tests that works somewhere.
- [ ] No name, address or phone of a person, and no address, port or path of a real server.
- [ ] Errors and logs say what went wrong without showing a secret. Something of another workspace is "not found", never "forbidden".
- [ ] Nothing tells how to use a weakness that is not corrected yet.

What the code does:

- [ ] Access: a new route is in `reference.go` with the right access, and loads what it needs within the workspace. A key that only reads changes nothing, and an AI agent gets only what it should.
- [ ] What comes in: it has a limit of size and is checked before it is used. Paths go through `os.Root`, values go to the database as parameters, and nothing that people write reaches a shell.
- [ ] What goes out: a connection to an address that people choose goes through `netguard`.
- [ ] What is shown: a file or a page that people or workflows made is never served as a page of the panel. A visitor of an app gets only what the page draws.
- [ ] Secrets: a setting that holds one says so (`Secret`), and no way of reading gives it back.
- [ ] Accounts: checking a password has a limit of tries, and signing in is always in the activity log.
- [ ] Activity: every change is written there, with who made it.
- [ ] Libraries: a new one has a permissive licence, is looked after, and has a fixed version. A download is checked by its sum.
- [ ] Tests: a correction of security has one that fails without it.

`go run github.com/capikit/checks/cmd/check-private origin/main HEAD` looks for addresses, keys and home folders in what a branch adds, and `go run github.com/capikit/checks/cmd/check-private all HEAD` in the whole history, before the first push of a repository. CI runs it, and gitleaks too. A line that has to stay ends with `private-check: ignore`.

If something leaked, change the key or the password first. Taking it out of the code comes after, because copies of the repository already have it.

## Pull requests

Work on a short branch, with small commits that follow [Conventional Commits](https://www.conventionalcommits.org). The pull request says why, how it was tested, which screens were used and what the security review found.

Commits are public, so they carry the address without a mailbox that GitHub gives you (Settings > Emails), and a hook refuses any other:

```bash
git config core.hooksPath .githooks
git config user.email "ID+NAME@users.noreply.github.com"
```

CI runs what the change needs. When only the docs change, it runs the tests that read them. When only the panel changes, it runs its tests, the browser and those. For the rest it runs everything, and the three databases. All of it passes before the merge.

## Releases

A release is a pull request that only raises `VERSION`. After the merge GitHub builds it and publishes a pre-release, which no server takes yet. Its notes are the file `.github/notes/v1.2.3.md`, with the name of the version, or else the list of pull requests. Who has the release key then runs, on their own computer:

1. `make sign-modules`, when an official module changed. It shows what is new, signs the list of the modules and publishes it, and servers take it within 12 hours. The next step refuses to go on without it.
2. `make sign-release VERSION=v1.2.3`. It asks for the password of the key and does the rest by itself: it builds the same files, compares them with the published ones, signs their sums and marks the release as the latest. If one file is different, nothing is signed.

Servers and the installer take only what is signed. Both commands need `git` and `gh`, already signed in to GitHub. To sign without typing, have the password in `CAPIKIT_RELEASE_PASSWORD`.

### The key

The key is a file that proves who made a release. It is made only once, and is the same for the whole family:

```bash
make new-key
```

It asks for a new password, of at least 16 characters, and leaves two halves:

- **The private one** is the file `~/.config/capikit/release.key`, closed with that password. It never goes to GitHub. `CAPIKIT_RELEASE_KEY` can name another file.
- **The public one** goes in the program, the installer and `SECURITY.md`. It is not a secret: commit the three files. The other tools of the family need the same one.

Then keep a copy of the private file and its password outside of this computer, for example in a password manager. To sign on another computer, put the copy in the same place there.

Without the file or without its password, nothing more can be signed, and nobody can get them back. What is installed goes on working, but only takes releases of the key that it knows. In that case, move the old file away, run `make new-key` again, sign the modules and a release, and tell people to install capiflow once more.
