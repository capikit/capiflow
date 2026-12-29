# The capiflow command

With `capiflow` you do from a terminal, or from a script, what you do on the screen. After this page you can install it on your computer, sign in, find the command for each task and use it in an automated job.

## Install it on your computer

`capiflow` is one program for Linux, on 64-bit PC and ARM computers. Your server already has it. To control the server from your own computer, install it there too:

```bash
curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
```

It is installed for you only, without `sudo`, and the installer checks the signature of what it downloads. Later, `capiflow local update` brings your copy to the latest version.

## Sign in

1. Run `capiflow login https://capiflow.example.com --name harbor` with the address of your server. The name is what you will call it in other commands.
2. Your browser opens a page of the server. Check that it shows the same code as the terminal.
3. If you have several workspaces, choose the one to start in. Then press **Authorize**.
4. The terminal says who you are signed in as. From now on, every command acts on that server.

On a computer without a browser, open the address it prints on any other device. You have 10 minutes to answer.

The terminal gets a key of its own, listed in **Settings** → **My account** → **API keys**. Delete the key there to end the access of that terminal. `capiflow logout` only makes your computer forget it.

On the server itself you do not sign in: `sudo capiflow` followed by a command already acts on it. When you [started capiflow yourself](install.md#try-it-on-your-own-computer-first), on your own computer, the command works there without `sudo`.

## Choose the server and the workspace

One sign-in covers all your workspaces on that server. `capiflow use` alone lists the servers you signed in to and the workspaces of the current one, with `*` on where the next commands act:

```text
   SERVER  ADDRESS                       ACCOUNT          VERSION  UPDATE
*  harbor  https://capiflow.example.com  ana@example.com  v0.1.0
   test    https://test.example.com      ana@example.com  v0.1.0

   WORKSPACE  ROLE
   Main       owner
*  Marketing  editor
```

| To | Type |
|---|---|
| Switch workspace | `capiflow use Main` |
| Switch server | `capiflow use test` |
| Switch both | `capiflow use test/Main` |
| Run one command somewhere else, without switching | add `--workspace Main` or `--context test` |
| See what the workspace has, and which workflows keep failing | `capiflow status` |

An empty list says in which workspace it looked, and which others have something.

## How a command is built

Say the thing, then what to do with it, then its name: `capiflow workflow run "Quote requests"`. Wherever they make sense, the verbs are the same:

| Verb | What it does |
|---|---|
| `list` | Shows all of them |
| `show` | Shows one, with its state |
| `create` | Makes a new one |
| `edit` | Changes the fields you give and keeps the others |
| `delete` | Removes one, after asking |

Each thing also has actions of its own, such as `run`, `publish` and `restore`. Put `--help` after any command to see its options, with examples. Apps are made on the screen or [from a file](yaml.md#an-app).

## Workflows and runs

| To | Type |
|---|---|
| Run a workflow and see each step | `capiflow workflow run "Quote requests"` |
| Give it data to start with | `capiflow workflow run "Quote requests" --data '{"name": "Ana Lima"}'` |
| Run it only up to one step | `capiflow workflow run "Quote requests" --up-to "Save the request"` |
| Run it from one step on, with the data of the last run | `capiflow workflow run "Quote requests" --from "Save the request"` |
| See what it would do, changing nothing | `capiflow workflow run "Quote requests" --check` |
| Publish it and switch it on | `capiflow workflow publish "Quote requests"` |
| Switch it off, or on again | `capiflow workflow deactivate "Quote requests"`, or `activate` |
| Bring version 3 back to the draft | `capiflow workflow restore "Quote requests" 3` |
| List the runs that failed | `capiflow execution --failed` |
| See what each step of a run did | `capiflow execution logs RUN` |
| Say yes to a run that waits for an answer | `capiflow execution wait approve RUN` |

`capiflow workflow run` uses the draft, not the published version. `RUN` is the long code that the list of runs shows.

## Tables and apps

| To | Type |
|---|---|
| Read the newest rows | `capiflow table row list quotes --sort -id --limit 20` |
| Add a row | `capiflow table row create quotes --set name="Ana Lima" --set people=12` |
| Import a spreadsheet saved as CSV | `capiflow table import quotes quotes.csv --create` |
| Save a table as CSV | `capiflow table export quotes -o quotes.csv` |
| Choose who opens an app | `capiflow app access quotes internal` |
| See how an app was before, and go back | `capiflow app versions quotes`, then `capiflow app restore quotes 3` |
| Make a personal link to an app | `capiflow app link create quotes --for "Bruno Reis"` |

## Connections and the assistant

| To | Type |
|---|---|
| See the connections of the workspace | `capiflow connection` |
| Make one, and be asked for its password | `capiflow connection create "Shop mailbox" --type smtp` |
| See whether one works | `capiflow connection test "Shop mailbox"` |
| Connect a provider of AI models | `capiflow provider create Groq --kind groq --ask-key` |
| Ask the assistant for something | `capiflow assistant ask "List the runs that failed today"` |

Containers belong to a [capibox](capibox.md), which has a command of its own, `capibox`.

## People and the server

| To | Type |
|---|---|
| Add to the workspace somebody who already has an account | `capiflow workspace member add bruno@example.com --role editor` |
| See who did what | `capiflow workspace audit` |
| Make a backup now | `capiflow admin backup create` |
| Update the server | `capiflow admin update` |
| Update the computer where you type it | `capiflow local update` |

The commands under `capiflow admin` are for administrators of the server. Those under `capiflow local` act on the computer where you type them, and [Install it](install.md) uses them. Making a key, creating an account and installing an integration need a person signed in on the screen, so that a stolen key cannot do them.

## Before something changes

A command that changes something first says where it is about to act:

```text
→ harbor (https://capiflow.example.com), workspace Marketing
```

`delete` also asks if you are sure. With `--yes` it does not ask, which is what a script needs. Before you apply a file, `capiflow diff` shows what would change and changes nothing.

## Use it in a script

With `-o json` or `-o yaml`, a command that shows something prints only the data:

```bash
capiflow execution --failed -o json | jq -r '.[].workflowName'
```

When a command fails it ends with an error code, so the script can stop there. `capiflow workflow run` also ends that way when the run fails.

Nobody can sign in from an automated job. Make a key in **Settings** → **My account** → **API keys** with the access **Terminal and REST API**, keep it among the secrets of the service that runs the job, and set these variables:

| Variable | Value |
|---|---|
| `CAPIFLOW_SERVER` | The address, such as `https://capiflow.example.com` |
| `CAPIFLOW_TOKEN` | The key |
| `CAPIFLOW_WORKSPACE` | The workspace, by name or id. Needed when the key reaches more than one |

The job then runs commands without `capiflow login`. This one checks all the files of a folder, and applies them only when none has a mistake:

```bash
capiflow apply --strict --publish -f workflows/
```

[Files instead of clicks](yaml.md) explains these files.

## Let the Tab key complete what you type

There are two lines, one for bash and one for zsh. Run the one for the shell you use, only once, and open a new terminal:

```bash
echo 'source <(capiflow completion bash)' >> ~/.bashrc
echo 'source <(capiflow completion zsh)' >> ~/.zshrc
```

The Tab key then completes commands, options and the names of your servers and workspaces. `capiflow completion --help` shows the other shells.

## When a command is refused

| Message | What to do |
|---|---|
| `not logged in` | Run `capiflow login` with the address of your server |
| `the server refused the token` | The key was deleted. Sign in again |
| `not allowed` | Your role in the workspace, or the key, does not allow it |
| `no workspace chosen` | Choose one with `capiflow use`, or set `CAPIFLOW_WORKSPACE` in a script |
| `no workflow named` | Look at the current workspace with `capiflow status`, then at the name |
| `cannot reach` | Check the address and whether the server is on |
| `Warning: your capiflow is` … | Your copy is older than the server. Run `capiflow local update` |
