<img src="docs/images/logo.png" width="88" alt="The mark of capiflow: the head of a capybara">

# capiflow

Automate work on your own server: workflows, tables, small apps, and an assistant that builds them with you.

A workflow is a list of steps that runs by itself: at a time of day, when somebody sends a form, when another program calls, when a message arrives. You ask for it in plain words, draw it on the screen or write it in a file. All three make the same thing.

![A workflow on the screen: an order arrives, it is saved in a table, and when it is large the team gets an e-mail](docs/images/editor.png)

## Why it exists

- **One place:** workflows move the information, tables keep it and apps show it. There is one program to install, with no other database, web server or account at another company.
- **Nothing hidden:** the assistant builds with ready steps and blocks, not with a page of code that nobody can change later. You see each step, open it and correct it.
- **Careful:** a change waits as a draft until you publish it. Each run keeps what every step received and gave, and a run can wait for a person to say yes.
- **Yours:** the data is in one folder of your server. Passwords and keys are kept encrypted, and each person sees only the workspaces they belong to.

The panel is in English, Portuguese and Spanish, for a computer and for a phone.

It has two sisters, and each works alone: [capibox](https://github.com/capikit/capibox) runs the containers of a server, and capinfra looks after many servers over SSH.

## Install

On a server, this installs it and starts it as a service. It needs a 64-bit Linux, PC or ARM, with systemd:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sudo sh -s -- --server
```

On your own computer, this installs only the command, for you alone and without root:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
```

To build it from the code you need [Go](https://go.dev) 1.27 and [Bun](https://bun.sh) 1.5 or newer. `make build` makes `dist/capiflow`.

[Install it](docs/guide/install.md) goes on from here: a domain with HTTPS, the first account, and what to do on a network that the internet does not reach.

## The first five minutes

This runs on your own computer, with Linux and without root. The second line makes the master key, which encrypts the passwords you save:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
capiflow local keygen > ~/capiflow.key
chmod 600 ~/capiflow.key
capiflow local run --master-key-file ~/capiflow.key
```

**1. Create your account.** Open `http://127.0.0.1:7272` and fill in the page. This first account is the administrator.

**2. Write a workflow.** Save this as `quotes.yaml`. A form asks for a name and a request, and each answer goes into a table:

```yaml
table: quotes
columns:
  - {name: name, type: text}
  - {name: request, type: text}
  - {name: answered, type: boolean}
---
workflow: Quote requests
steps:
  - name: Ask for a quote
    type: trigger.form
    with:
      path: quote
      title: Ask for a quote
      fields:
        - {label: Name, name: name, required: true}
        - {label: "What do you need?", name: request, type: textarea, required: true}
  - name: Save the request
    type: table.insert
    with:
      table: quotes
      values:
        name: "{{ $json.name }}"
        request: "{{ $json.request }}"
```

**3. Put it to work.** In another terminal, this makes the table and the workflow, and switches the workflow on:

```bash
capiflow apply -f quotes.yaml --publish
```

**4. Use it.** Open `http://127.0.0.1:7272/form/quote`, fill it in and send it. Then see that it ran, and what it saved:

```bash
capiflow execution
capiflow table row list quotes
```

The same workflow is in the panel, under **Automations**, where you can go on with the mouse. `Ctrl+C` in the first terminal stops the server, and what you made stays.

On the computer of the server, the command needs no sign-in. From another one, `capiflow login https://capiflow.example.com` opens the browser once and asks you to confirm.

## An app with a table

A table keeps rows, like a sheet of a spreadsheet. Workflows write in it, people open it under **Data**, and apps show it:

![The orders of a shop in a table, with the day, the channel, the customer and the total of each one](docs/images/data.png)

An app is a page made of blocks: numbers, charts, lists, forms and buttons. This one shows the requests, and lets you mark the ones you answered. Save it as `app.yaml`:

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
        with: {title: All requests, table: quotes, columns: "name, request, answered", edit: true}
```

```bash
capiflow apply -f app.yaml
capiflow app
```

The second command says where it opens. An app can be for your team, for who has a link, or for everyone, and can have an address of its own, such as `quotes.example.com`.

![An app that shows the sales of a shop: numbers, a chart for each day and one for each channel](docs/images/app.png)

## The assistant

Give it a model to think with, in **Settings** → **Workspace** → **AI providers**: a key of an AI service, or a model that runs on a computer of yours. Then write what you want in the box of the first page:

> Every Monday at 8, send me an e-mail with the quotes that nobody answered.

It builds the workflow on the screen while you watch, tests it, corrects what went wrong and asks when it cannot decide. It never publishes: that is yours to do. The round button on every page opens it again, to change an app, to explain why a run failed or to answer how something works. From a terminal it is `capiflow assistant ask`.

An AI agent of your own can work here too, at the address of the server followed by `/mcp`. See [Connect an AI agent](docs/guide/mcp.md).

## With a capibox

Workflows, tables, apps and code in JavaScript need nothing else. Connect a [capibox](https://github.com/capikit/capibox) for what needs a container: code in Python and other languages, a program that converts a file in the middle of a workflow, or each push to git that puts a new version of a program to work.

![A workflow that delivers a shop: the code changes and is brought to the capibox, its image is built, the files of the repository are applied, and the shop starts again](docs/images/deploy.png)

[Use a capibox](docs/guide/capibox.md) shows how to connect one, and [Deploy from git](docs/guide/deploy-from-git.md) builds a workflow like this from beginning to end.

## The commands

| I want to | Command |
|---|---|
| See how everything is | `capiflow status` |
| Run a workflow now | `capiflow workflow run "Quote requests" --data '{"name": "Ana Lima"}'` |
| See the runs that failed | `capiflow execution --status error` |
| Go back to an earlier version | `capiflow workflow restore "Quote requests" 1` |
| Ask the assistant | `capiflow assistant ask "Why did the last run fail?"` |
| Bring a spreadsheet in | `capiflow table import customers customers.csv --create` |
| See what a file would change | `capiflow diff -f quotes.yaml` |
| Write everything to a file | `capiflow export -o everything.yaml` |
| See how a step is written | `capiflow explain table.insert` |
| Change workspace or server | `capiflow use` |
| Make a backup | `capiflow admin backup create` |
| Update the server | `capiflow admin update` |

The commands follow a single rule: **the kind of thing and what to do with it**, like `capiflow workflow list`. All of them have `--help`. [The capiflow command](docs/guide/cli.md) says the rest.

## The guide

[The user guide](docs/guide/README.md) starts from zero, for people who never saw a server and for those who run one. The assistant answers from it too.

- **To begin:** [What capiflow is](docs/guide/what-it-is.md), [Your first automation](docs/guide/first-automation.md), [Your first screen](docs/guide/first-screen.md) and [Ideas to start with](docs/guide/ideas.md).
- **To build:** [Ask the assistant](docs/guide/assistant.md), [Workflows](docs/guide/workflows.md), [When they start](docs/guide/triggers.md), [Tables](docs/guide/tables.md), [Apps](docs/guide/apps.md) and [Integrations](docs/guide/integrations.md).
- **To look after a server:** [Install it](docs/guide/install.md), [Settings](docs/guide/configure.md), [Backups](docs/guide/backups.md), [Update it](docs/guide/update.md) and [Keep it safe](docs/guide/safety.md).
- **For developers:** [Files](docs/guide/yaml.md), [The REST API](docs/guide/api.md), [All the steps](docs/guide/steps.md) and [Write an integration](docs/guide/write-an-integration.md).
- **When it does not work:** [When something goes wrong](docs/guide/problems.md).

## Change capiflow

[AGENTS.md](AGENTS.md) has the rules and says where each thing is, for people and for AI agents. [The other pages](docs/README.md) say how it works inside, and how to add a step or a module. A security problem is reported as [SECURITY.md](SECURITY.md) says.

The licence is [Apache 2.0](LICENSE), and [NOTICE](NOTICE) names what comes from others.
