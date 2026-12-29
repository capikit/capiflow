# Files instead of clicks

A workflow, a table or an app that you build on the screen can also be a text file. After this page you can keep those files in git, see what a change would do before it happens, and apply the same files on more than one server.

Files are worth it when a change should be read by somebody before it goes live, when you want a history of who changed what, or when the same thing has to exist on two servers. The screen and the files act on the same things, so you can use both.

The files are YAML, a text format where the indentation says what belongs to what. The commands are part of [The capiflow command](cli.md).

## Export what you already have

```bash
capiflow export workflow "Quote requests" -o quote-requests.yaml
capiflow export table quotes -o quotes-table.yaml
capiflow export app quotes -o quotes-app.yaml
capiflow export -o everything.yaml
```

The last one writes all the workflows, tables and apps of the workspace in one file, with a line `---` between them. The file of a table has its columns and not its rows. For the rows, use `capiflow table export`.

## See the difference, then apply

1. Change the file in your editor.
2. Run `capiflow diff -f quote-requests.yaml`. It checks the file and lists what would change, without changing anything.
3. Run `capiflow apply -f quote-requests.yaml`. A workflow changes only in its draft, so the published version keeps running.
4. When the draft is good, run the same command with `--publish`. It publishes the workflow and switches it on.

Only workflows have a draft. A table or an app changes as soon as you apply its file.

This is what `capiflow diff` answers when two values of a workflow changed:

```text
workflow "Quote requests" would be updated
  ~ steps.Large order?.with.condition: "{{ $json.people >= 20 }}" -> "{{ $json.people >= 30 }}"
  ~ steps.Tell the owner.retry: 2 -> 3
```

A `+` is something new, a `-` is something that leaves and a `~` is something that changes. Applying the same file twice changes nothing the second time.

A setting that a step or a block does not have is only a warning, and so is a table that does not exist. With `--strict` it becomes an error, which is better for an automated job.

Give a folder to apply every file in it, as in `capiflow apply -f workflows/`. All of them are read and checked first, so a mistake in one means that nothing changes. The tables go first, then the workflows and then the apps, whatever the names of the files.

## A workflow

This one opens a form, saves each request in a table and sends an e-mail when the order is large:

```yaml
workflow: Quote requests
steps:
  - name: Ask for a quote
    type: trigger.form
    with:
      path: quote
      title: Ask for a quote
      fields:
        - {label: Name, name: name, required: true}
        - {label: Phone, name: phone, required: true}
        - {label: "What do you need?", name: request, type: textarea, required: true}
        - {label: "How many people?", name: people, type: number}
  - name: Save the request
    type: table.insert
    with:
      table: quotes
      values:
        name: "{{ $json.name }}"
        phone: "{{ $json.phone }}"
        request: "{{ $json.request }}"
        people: "{{ $json.people }}"
  - name: Large order?
    type: core.if
    with:
      condition: "{{ $json.people >= 20 }}"
    next:
      true: Tell the owner
      false: end
  - name: Tell the owner
    type: email.send
    connection: Shop mailbox
    retry: 2
    with:
      to: ana@example.com
      subject: "Quote for {{ $json.people }} people"
      text: "{{ $json.name }} ({{ $json.phone }}) asks for: {{ $json.request }}"
```

Steps run from top to bottom. `with` holds the settings of a step. `connection` is the name of an account saved in the workspace, which has to exist before you apply the file. `next` is needed only where the path divides: each way out names the step it leads to, and `end` stops there.

## A table

```yaml
table: quotes
columns:
  - {name: name, type: text}
  - {name: phone, type: text}
  - {name: request, type: text}
  - {name: people, type: number}
  - {name: answered, type: boolean}
```

The types are `text`, `number`, `boolean`, `date` and `json`.

## An app

```yaml
app: Quotes
slug: quotes
access: internal
pages:
  - title: Quotes
    blocks:
      - {type: stat, x: 0, y: 0, w: 4, h: 3, with: {label: Requests, table: quotes, op: count}}
      - type: table
        x: 0
        y: 3
        w: 12
        h: 8
        with: {title: All requests, table: quotes, columns: "name, phone, request, people, answered", sort: created_at, desc: true, edit: true}
```

A page is a grid of 12 columns. `x` and `y` say where a block starts, `w` and `h` its width and height. `access` is `internal`, `restricted` or `public`, as in [Share an app](share-an-app.md).

## What belongs to a capibox

A file that begins with `kind:` describes a container, a domain or something else of a [capibox](capibox.md). `capiflow apply` refuses it, because the command for it is `capibox apply`. In a workflow, the step **Apply files** takes both, from the same folder of a repository: see [Deploy from git](deploy-from-git.md).

## What applying does to what exists

| The file starts with | It is matched by | Applying it |
|---|---|---|
| `workflow:` | Its name, inside the project | Replaces all the steps of the draft |
| `app:` | Its `slug` | Replaces the whole app |
| `table:` | Its name | Adds the columns that are missing. It never removes a column or a row |

The file wins over what somebody changed on the screen in the meantime, and `capiflow diff` shows it before it happens. Nothing is deleted for not being in a file. To remove something, delete it on the screen or with `capiflow`.

## Passwords and keys

An export leaves out what was saved as a secret. A connection appears by its name. A secret setting of a step appears as `••••••••`: while the dots are there, the value saved on the server stays.

On another server there is no saved value yet. Create the connections there first, with the same names, and write the value where the dots are.

> [!WARNING]
> A key typed in an ordinary field, such as a header or the address of a call, goes out in the file as it is, and `capiflow export` names the steps where it finds one. Keep keys in a [connection](connections.md), and read a file before you put it in git.

## Projects and folders

A line `project: Sales`, after the name, puts it in a project that already exists. Without it, a workflow goes to the first project, and a new table or app stays in no project. A workflow and a table may also have `folder`, with the path of a folder of that project, such as `folder: Quotes/2026`. Without that line, a workflow that exists stays in the folder where it is.

## Find out what you can write

```bash
capiflow explain workflow
capiflow explain types
capiflow explain email.send
capiflow explain app
```

`types` lists the steps of your server, and the name of a step shows its settings with an example. `app` lists every block of an app, and `table` the types of columns.

## Let the server apply a folder

The server watches a folder of its own and applies each file a few seconds after it changes, without `capiflow`. Workflows are published too. In a normal installation the folder is `/opt/capiflow/data/manifests`.

- A file directly in the folder goes to the oldest workspace. For another one, put it in a subfolder with the name of that workspace.
- Deleting a file deletes nothing on the server.

Administrators see each file and its result with `capiflow admin manifest`, or in **Settings** → **Server** → **Manifests folder**. The setting `manifests.dir` chooses another folder, and `off` turns this off.

## When a file is refused

| Message | What to do |
|---|---|
| `there is no connection named` | Create the connection in this workspace, with that same name |
| `there is no project named` | Create the project, or correct `project` |
| `field … not found in a step` | A field is misspelt or in the wrong place. The message says the line |
| `this is a container of capibox` | Apply it there, with `capibox apply -f` and the name of the file |
| `holds the hidden mark of a secret` | Write the value where the dots are |
| `not valid YAML` | Put quotes around text that has `:`, `?` or `,` |
