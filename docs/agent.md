# The AI assistant

The assistant builds workflows, tables and apps from what a person asks in a chat, and
tests what it built. Its prompt, its tools and its conversations are in
[`internal/agent`](../internal/agent). The loop of a turn and the providers of models are in
[`github.com/capikit/assistant`](https://github.com/capikit/assistant), which other tools use
too: what is said below of them is changed there.

## Two kinds of conversation

- **In a workflow's editor**: that workflow's conversation (`/workflows/{id}/conversation…`),
  one for each person and workflow.
- **On every other screen**: the workspace assistant (`/assistant/conversation…`), one
  conversation for each person and workspace. It belongs to no workflow (`workflow_id` is
  empty). It opens the workflow it is to work on (`open_workflow`) or makes one
  (`create_workflow`), and the tools that read, change and test a workflow work on that one
  until it opens another (`openflow.go`). The next message opens the same one again.

A message to the workspace assistant carries `page {kind, id, name, path}`, the screen it was
written from, so "this app" means the open one. Its events go to the conversation's own topic
(`/assistant/events`). Only that person, or an administrator of the workspace, answers its
questions and approvals.

In the terminal, `capiflow assistant ask "…"` writes to the workspace assistant and
`capiflow assistant ask "Daily report" "…"` to the assistant of a workflow.

## A turn

1. `Agent.Send` stores the message and starts the turn in the background. A conversation has
   one turn at a time; `Stop` ends it.
2. The loop (`assistant.Run`; `host.go` is what it reaches of capiflow) sends the conversation
   and the list of tools to the model, runs the tools it asks for, and sends their results
   back, until the model asks for none. A turn has at most 60 steps, and a subagent 25. At
   the limit the model writes a short summary: what it did, what failed, what is left.
3. Each text, thought, call and result is stored as an `llm.Part` and published, so the panel
   shows it live and after a reload.

**The prompt** (`prompt.go`) is the same in every turn, so that providers can cache it. It
says what a good result is, how workflows work, where things belong and how to go about it,
and has one line for each type of step (`stepIndex`). What only one tool needs is in the
description of that tool, or in `app_guide`. What changes goes in a hidden note with each
message: the mode, the revision of the workflow, the address of the server, and the date and
time on the clock of whoever writes (`timezone`, `clock.go`): "every Monday at 8" is their 8
o'clock.

**The same call again.** A call that gives the same result as before gets a note that says so;
after three times it is not made. Calls about something that moves by itself (a run, a job of
a capibox) may be made six times, each after a longer wait. Any change starts the count again.
`host.go` says which tools only read, and which show what moves. A turn that gets only refused
calls three times in a row ends.

**A call that did not finish.** A turn can stop while a tool waits for the person.
`assistant.History` gives such a call a result that says it was interrupted, because
providers refuse a call without one.

**A message in the place of an earlier one.** `replaceFrom`, the id of a message of the
person, removes it and all that follows before the new text is added. Only the conversation
goes back; what was built stays.

**Links are whole.** Tools return full addresses, and the prompt forbids made-up domains.
Small models sometimes copy an id wrong: `mendAddresses` (`addresses.go`) puts the right one
back when only one id of the workspace is nearly the same.

**Turns are stored** in `agent_turns`: when each began and ended, how (`done`, `failed`,
`stopped`, `interrupted` by a restart) and why. `GET …/conversation` returns the last ten, and
`lastError` when the newest did not end well.

**A process of its own.** With `roles.assistant: process` the loop runs in a second process of
the same program (`remote.go`). Tools, storage and approvals stay in the server, and so do
subagents, external agents and summaries. See [Internals](internals.md#the-three-processes).

## The look at the end of a turn

A model may say "tested and working" about steps that no test ran. So a turn that changed
something gets the facts before it ends, next to the person's last message (`lookover.go`):

- when each workflow starts, in words, and what a caller gets;
- which steps the tests of this turn ran as they are now, and where the last one failed;
- what is unfinished (`unfinished.go`): steps of a type that is not here, empty settings, steps
  that nothing leads to, tables and columns that do not exist, pauses nobody can end, steps
  still named after their type, addresses that are only examples;
- reads of a table that found no row, with their conditions;
- steps without a connection, unless the person was asked for it and closed the form;
- rows the tests left in a table made in this turn;
- who opens each app, and what is wrong in it.

The model corrects what does not match and writes its last message again, or answers `OK`. The
person sees only what comes of it. There is a second look only when something new is wrong. A
small model is asked only about what is known to be wrong. Plan mode, subagents and external
agents have no such look.

## Tools

| Tool | What it does |
|---|---|
| `open_workflow`, `create_workflow` | choose the workflow to work on; only in the workspace assistant |
| `get_workflow` | the draft, with what is `unfinished` and the steps without a connection |
| `search_node_types`, `get_node_type` | find a type of step, installed or not; read how it is set |
| `apply_patch` | change the draft with a list of operations. What can only mean one thing is read as that (`ops.go`, `params.go`). Anything else that is wrong refuses the whole patch and says how the step is set |
| `set_workflow_info` | the description, or a name for a workflow without one. A name that a person gave stays, unless they ask for another |
| `pin_data` | sample output for a step |
| `run_workflow` | test the draft (`testrun.go`) and tell what each step gave. `triggerData` is what the trigger receives, and `answers` is how each pause ends. A run that pauses comes back at once. With `check: true` nothing is changed |
| `list_executions`, `get_execution` | past runs; one run, or what one step received and gave |
| `list_workflows` | the workflows, and which can be called with `flow.call` |
| `list_tables`, `query_table`, `create_table`, `edit_table` | the tables. A new one goes in the project of the workflow. Deleting a column that holds data is asked about in every mode |
| `list_apps`, `get_app`, `app_guide`, `save_app`, `save_app_page`, `list_media` | the apps, the guide to writing one (`domain.AppGuide`), and the uploaded pictures |
| `write_site`, `product_docs` | a site with the documentation (below); the documentation itself |
| `list_projects`, `create_project` | the projects |
| `list_credentials`, `request_credential` | the connections, without their values; a form where the person makes one |
| `list_capibox` | what the capibox of the workspace has of one kind (container, job, build, volume, registry, domain or addresses), and how each one is (`capibox.go`) |
| `ask_user` | short questions with answers to click |
| `fetch_url` | read a public web page |
| `delegate_task` | give a task to a subagent |

**Apps.** A new app sent before `app_guide` was read is answered with the guide and saved on
the next call. `access: public` needs `publicBecause`, words copied from the person's message;
without them the app is saved for members only. What is saved is put in order first
(`app_pages.go`), and `look` in the answer lists what leads nowhere or shows nothing
(`app_trouble.go`). An app's own address (`domain`) is set by a person, in the app's settings.

### Containers belong to a capibox

capiflow runs no containers, and the assistant has no tool that makes one. When somebody asks
for a program that must stay running, or for a database in a container, it says that a capibox
does that.

A workflow can ask a capibox for work with the steps `capibox.run`, `capibox.job`,
`capibox.build`, `capibox.action`, `git.fetch` and `files.apply`. `list_capibox` gives the names
that are there, so that a step gets one that exists; it only reads. A step takes the only
connection of the type `capibox` that the workspace has. When there is none, or when there are
several and the step does not say which, the assistant is told (`unconnected` in
`unfinished.go`). A person makes the connection, because it holds an API key.

A workflow may hold steps of a type that capiflow does not have, such as `job.run`. The
assistant is told what to use in its place (`nodes.UnknownType`).

### Tables of other work

Steps find a table by its name in the whole workspace, so a new workflow could write into the
data of another. `apply_patch`, `create_table`, `save_app` and `save_app_page` refuse to write to
a table that another workflow or app fills, or that has rows in another project
(`table_owner.go`). They answer whose it is, and give a name that is free. The assistant may
write there when:

- the conversation made the table, or the workflow or app that fills it;
- the workflow or app that it changes wrote there already;
- the person named that table, in a message or in the answer to a question.

Any table may be read.

### Sites with the documentation

`write_site` (`site.go`) makes an app out of the [user guide](guide/README.md), in the language
it is told. The server goes through the pages and has the model write each one in a request of
its own (`site_write.go`), three at a time:

- The names on the screen, the names in the examples and the titles of links are put in the
  text before the model gets it (`names.json`). The words for each thing come from
  `terms.json`. A site in English is a copy, made without a model.
- Each page is compared with its source (`internal/mdpage`): headings, items, tables, code,
  links, sentences left in English. A section that lacks something is asked for again, up to
  twice. What still differs is in the answer (`toCheck`).
- A model with a large window reads each page a second time against its source and proposes
  exact changes.
- A page is saved as soon as it is ready, with marks of its source. The same call goes on from
  where it stopped, and later writes only the sections whose source changed. A page that
  somebody changed is left alone, unless `rewrite` names it.
- A call takes about twenty minutes at most. A turn that would end with pages missing is sent
  back to it.

## Modes and approvals

| Mode | Changes to the draft | Runs |
|---|---|---|
| `plan` | none: it talks and proposes | none |
| `ask` | each one waits for the person's yes | those with a step that writes, or that can lose something, wait |
| `auto` | made at once | those with a step that can lose something wait |

What a step can do is its **risk**: `read`, `write` or `destructive`. It comes from the type of
the step (`Descriptor.Risk`) and, for some types, from a setting (`RiskBy`): `docker.volume`
with `remove` and `capibox.action` with `remove` or `exec` are destructive. A check run never
waits. Tables, apps and projects are made without a question in `ask` too, but deleting a column
that holds data waits in every mode, unless the same turn made the table.

Approvals, questions and forms for a connection are **interactions**: cards in the chat, or
`capiflow assistant interactions` in the terminal. Each one waits up to 30 minutes and says
what it is about: the steps a change adds, changes and removes (`steps`), the steps that a test
makes act (`acts`), and the pauses that the assistant ends itself in that test (`answers`).
A person publishes, always.

## Subagents

`delegate_task {role, title, task}` starts a run with a history of its own and fewer tools
(`subagents.go`). Several in one answer run at the same time. Only the report comes back.

| Role | What it does |
|---|---|
| `researcher` | learns an API and finds the steps that fit; only reads |
| `tester` | runs the workflow and corrects it until it works |
| `reviewer` | looks for mistakes and risks before the end; only reads |

Each role can have a provider and a model of its own (`Options.Subagents`). The steps and the
report are stored in `Meta` of the tool result, which models never get.

## Providers

`llm.Kinds` (`llm/kinds.go` of the library) lists every kind of provider, in two groups:

- `api`: an HTTP API that needs a key or the address of a server (Anthropic, OpenAI, NVIDIA,
  Groq, Gemini, Cerebras, OpenRouter, Ollama, OpenAI-compatible);
- `cli`: a program on the server, with its own login and plan (Codex, Claude Code, Antigravity,
  OpenCode). See [External agents](#external-agents).

`GET /api/v1/provider-kinds` returns the list and which programs are installed;
`capiflow provider kinds` prints it. A new kind is added there first.
`internal/providers` has those of each workspace, with their keys, and serves the steps that
ask a model.

The model, the provider and `effort` (`off`, `low`, `medium`, `high`, `max`; empty is `high`) go
with every message, so a conversation can change models between turns. A model field may hold
several models separated by commas: the next one is asked while the first is busy, does not
answer, or is not there for the account (`llm.StreamModels`).

### Small models and small plans

A run is compact (`compact.go`) when the model's window has fewer than 24,576 tokens, or when
the plan of the account takes only requests smaller than that. The server asks llama.cpp and
Ollama how large the window is; other providers are not asked.

- The prompt is short.
- In a workflow's editor there are 15 tools: find and read types of steps, read, change, name
  and test the workflow, list and read runs, ask the person, and list what there is. Apps,
  sites and subagents are left out.
- The workspace assistant has 16: workflows and runs, tables, apps, projects and
  documentation. To change a workflow it gives the address of its editor.
- An answer has at most 2,048 tokens, and never more than a quarter of the window.
- Old tool results are cut and the oldest turns are left out. What is stored does not change.

The prompt and the tools take about 12,000 characters, instead of about 37,000. A test keeps
them under 12,500.

### Long conversations

Before each call the size of the conversation is estimated, at 3.5 characters a token. Past a
share of the window, the same model summarises the older turns (`assistant.Summary`;
`summarize.go` has what a summary must say of a workflow).

| | Window under 24,576 tokens | Larger |
|---|---|---|
| Starts at | 60% of the window | 80% of the window |
| Kept word for word | a sixth of the window | a quarter of the window, at most 40,000 tokens |
| Summary | up to 150 words | up to 900 words, in sections |

The summary is added to the conversation as a part of its own; nothing is deleted, and the
person still sees every message. When a summary fails, the turn goes on. When a provider
refuses a call because it is too long, the conversation is summarised once and sent again.
`capiflow assistant compact` asks for a summary at any time, with `--focus` for what it must
keep. `GET …/conversation/context` says how full the window is; the panel shows it below the
message box.

### When a provider fails

- **Busy or unreachable** (408, 425, 429, 5xx, a server that restarts): the call is made up to 5
  times in all, after the wait that the provider asks for or 2, 4, 8 and 16 seconds
  (`llm.Retry`). For a 429 without a time the waits are 10, 20, 30 and 30 seconds. A call that
  already sent text is not repeated here.
- **An answer that stops**: each piece must come within 90 seconds. The step is asked again, up
  to three times in a turn, and the half that was shown goes away.
- **No answer**: a hosted provider has two minutes to begin, and one minute when the model field
  names another to ask next. The step is asked again up to three times.
- **A request larger than the plan takes in a minute**: the next model of the list is asked, or
  the request is made smaller (`Plan.Fit`). The limit is remembered for 30 minutes.

Each wait is an `agent.retry` event. When the turn gives up, `agent.finished` has the error and
a `reason` (`llm.Problem`), and the panel has a sentence for each.

## External agents

Codex, Claude Code, Antigravity and OpenCode run their own loop. They use a subscription in
place of an API key, and reach the assistant's tools over MCP:

1. Each turn gets a random token and the address `/api/v1/mcp/agent` (`assistant.MCP`). The
   token reaches the tools of that turn only, and ends with it. Tools, modes and approvals are
   the same as for any provider.
2. capiflow's prompt takes the place of the program's own, and the tools of the program (shell,
   files, web, subagents) are off.
3. The program runs in a folder of its own. Claude Code and Antigravity get only the
   environment variables on a list: no `CAPIFLOW_*` variable and no key.
4. The id of its session is stored as a `session` part, and the next turn resumes it. When the
   program no longer has it, a new session starts with the text of the conversation.

| Kind | Program | Signs in with |
|---|---|---|
| `codex` | `codex exec` (`codex.go`) | `codex login` |
| `claudecode` | `claude -p` (`claudecode.go`) | `claude` |
| `antigravity` | `agy`, with a state folder of its own (`antigravity.go`) | `agy --gemini_dir ~/.cache/capiflow/antigravity login` |
| `opencode` | `opencode run` (`opencode.go`) | `opencode auth login` |

Somebody signs in on the server, as the user that capiflow runs as. The form in Settings and
`capiflow provider kinds` give the whole command. The flags of each program, and the
reason for each, are in its file, in `llm/` of the library. `internal/providers/testdata/cli-runs.txt` shows what each one is started with.

In workflows these providers only write text. The step `ai.agent` needs an `api` provider.

## Rooms: several agents and people in one discussion

A room (`internal/room`) is a discussion between people and several AI agents, each with a
name, a model and an instruction. It is apart from the assistant of a workflow.

**Who may do what.** Every member reads a room. Who can edit writes, marks decisions, proposes
tasks, stops a round and asks an answer again. Only the person who made the room and the
workspace's administrators change the room and its agents, and approve a task.

**Who answers:**

- `@Name` calls that agent when it opens the message, or when no other agent is named;
- `@all` calls every agent, in the order of the room;
- a message without `@` calls every agent once, or nobody, as the room is set; one that names
  only people calls no agent;
- "Reply to" calls only the agent that wrote the answer;
- "Comment on proposals" asks each agent once about the latest answers;
- what an agent writes calls nobody.

**Rounds.** A room has one round at a time. The agents of a round do not see each other's
answers of that round. Agents on local servers and `cli` providers answer one at a time, and
those on hosted APIs `llm.room_parallel` at once. Opening the page never calls a model.

**What an agent gets** (`room.Build`): who is in the room, the rules, its instruction, the
decisions, the message it replies to, and the latest messages that fit its window. It gets no
tools, connections, logs or other conversations.

**Before the first call**, somebody agrees to send the room's content to the providers of its
agents (`acknowledge`). An agent with another provider asks again.

**Tasks.** "Assign task" gives one agent a task and, if wanted, a workflow. Nothing runs before
the person who made the room or an administrator approves it. With a workflow, its assistant
runs in `ask` mode with the agent's model, in a conversation of its own, and the last message
comes back to the room. Tasks about the same workflow run one after the other.

**A workflow's room.** A workflow can have one room, beside its editor. There each agent answers
as the assistant of that workflow, in `ask` mode, one at a time, and can propose changes. Only
the person who made the room or an administrator approves them.

The events of a room go to `GET /rooms/{id}/events`.

## Measuring the assistant (scenarios)

A **scenario** is a YAML file in `scenarios/`: a request that a person would make, in their
words, and what must be there and work afterwards.

```yaml
scenario: Purchase approval
ask: |
  When a purchase order comes by webhook with item, value and who asked, somebody has to
  approve it when the value is over 1000. Keep them all in a table with the status
  approved, refused or automatic.
expect:
  steps: [trigger.webhook, core.approval, "table.insert|table.upsert"]   # a|b: either
  requests:
    - send: {item: Pen, value: 10, who: Ana}
    - send: {item: Desk, value: 3000, who: Carla}
      approve: false
  rows:
    - [Pen, 10, Ana, automatic]
    - [Desk, 3000, Carla, refused]
```

`capiflow assistant check scenarios/*.yaml` runs them against the server of the current context.
For each one it makes a project with the tables of `given`, sends the messages in `auto` mode,
compares what was built with `expect`, uses it as people would, and deletes the project
(`--keep` leaves it). `--provider` and `--model` choose the model.

A scenario fails when the assistant stops at a question or an approval, when the turn ends in an
error, and when it takes longer than `timeout`. A form for a connection is closed, as somebody
without those details would do, and what was built is judged without it.

| Field | Meaning |
|---|---|
| `scenario` | its name |
| `ask`, `then` | the first message, and the ones that follow |
| `mode` | `auto` (the default) or `plan` |
| `timeout` | how long it may take; 10 minutes when it is left out |
| `given` | tables that are there before: a name and the text of a CSV file. Dates are written by their distance from today: `today`, `today-3`, `month` (the first day of this month), `month-1`. `today-0..6` repeats its line for each of those days |
| `expect.steps` | types of steps, and blocks of apps (`app.form`), that must be there; `a\|b` accepts either |
| `expect.min_steps`, `expect.max_steps` | the size of the workflow |
| `expect.mentions` | words that the settings of its steps or apps must have |
| `expect.public` | `true`: something opens without signing in; `false`: nothing does |
| `expect.check_run`, `expect.plans` | a check run works, and says these words in what it would do |
| `expect.requests` | calls to its webhook, in order: `send`, `approve` (the answer to the approval it stops at), `status` and `says` (what the caller gets) |
| `expect.forms` | its form, filled in by words of the labels: `fill: {"phone\|mobile": 555-0100}`, with `approve`, or `refused: true` when it must not be accepted |
| `expect.runs` | how many times the draft runs, by hand |
| `expect.rows` | rows that must be in its tables, whatever the columns are called |
| `expect.min_rows`, `expect.unique` | how many rows there are, and a column that never has a value twice |
| `expect.filled` | every block of its apps that reads a table shows something |

Numbers are compared by value (`R$ 1.234,50` is 1234.5), and words without capitals or accents.

- A request that the assistant got wrong for a person becomes a scenario.
- `expect` says what any right answer has and does, and uses what was built. A test checks this
  for every file.
- What nobody asked for is judged too: `public: false`, no invented rows.
- Run them on a test server before a release that changes the assistant. The workflows really
  run, and the model's tokens are spent. CI does not run them.

## Adding a tool

1. Declare it in `baseTools()` (`tools.go`): the name, a description written for the model, and
   the schema.
2. Write its handler and add it to `allHandlers()`.
3. Decide which subagents have it (`subRoles`), and whether a compact run does (`compact.go`).
4. Add its words to the panel's dictionary: `tool.<name>`, in the three languages.
5. Test it with the scripted model of `agent_test.go`.

## Naming a new workflow

A workflow without a name gets one from its conversation (`naming.go`): one small call to the
same model, beside the turn. It is tried at each message, and when the turn ends, until the
model can tell what the workflow does. A workflow that has a name is never renamed.
