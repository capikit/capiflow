# Settings of the server

capiflow works without touching any setting. This page shows where the settings are, how to change one safely and which ones people change most.

## Change a setting

The settings are in one file, `/opt/capiflow/config.yaml`. Every setting is already there, with a line that explains it. This example keeps the history of runs for 90 days, instead of 30:

```yaml config
exec:
  retention_days: 90
```

1. On the server, open the file with `sudo nano /opt/capiflow/config.yaml`.
2. Find the setting and change its value.
3. Save the file and run `sudo capiflow local config validate`. It ends with `ok`, or names the line that is wrong.
4. Run `sudo capiflow local restart`. It waits up to 10 minutes for running workflows to finish. When you changed an address or a port, it opens the new one and closes the old one.
5. Run `capiflow local status`. The last line says `answering at` and the address.

## Where a setting can come from

There are four ways to give a setting. When two of them disagree, the one higher in this table wins:

| Way | Example |
|---|---|
| Option of the command | `capiflow local run --port 8000` |
| Variable of the environment | `CAPIFLOW_PORT=8000` |
| The file | `port: "8000"` |
| The default | `7272` |

To get the name of the variable, write the setting in capital letters, with `CAPIFLOW_` before it and `_` in place of each dot. `exec.timeout` becomes `CAPIFLOW_EXEC_TIMEOUT`. Separate the values of a list with commas. An empty variable counts as absent, except for `docker_host` and `backup.schedule`, where empty means none.

On an installed server the variables go in `/opt/capiflow/capiflow.env`, one on each line. Keep there what is secret, such as the password of a database:

```text
CAPIFLOW_DB_DSN=postgres://capiflow:PASSWORD@example.com:5432/capiflow
```

## See the settings

| To | Type |
|---|---|
| See every setting, with its explanation and default | `capiflow local config example` |
| See the ones in effect | `sudo capiflow local config show` |
| Check the file | `sudo capiflow local config validate` |

`show` hides the secrets. All the commands of `capiflow local` read `capiflow.env` too, like the server does.

## Addresses and HTTPS

[Install it](install.md#give-it-an-address-with-https) shows how to use these, step by step.

| Setting | Default | What it changes |
|---|---|---|
| `address` | `127.0.0.1` | Who reaches the panel's own port: only this machine. `0.0.0.0` is every network the server is on |
| `port` | `7272` | The panel's own port |
| `public_host` | empty | The domain of the panel, such as `capiflow.example.com` |
| `acme.enabled` | `false` | Certificates for that domain and for the [addresses of your apps](share-an-app.md#https-at-that-address), on ports 80 and 443 |
| `acme.email` | empty | Where Let's Encrypt can write to you |
| `http_addr`, `https_addr` | empty | The public ports. With `acme.enabled` they are `:80` and `:443` by themselves |
| `tls.cert_file`, `tls.key_file` | empty | A certificate of your own, for the panel and for the names it covers. A renewed file is read within a minute |
| `trusted_proxies` | none | Web servers in front of capiflow whose word counts about a visitor's address |
| `secure_cookies` | not set | Where signing in needs HTTPS: at the domain of the panel when not set, at every address with `true` |

> [!WARNING]
> With `address: 0.0.0.0` on a server open to the internet, anyone reaches the page where you sign in, and passwords travel without encryption. Use a domain with HTTPS instead.

The service cannot read files under `/home` or `/root`. Keep a certificate of your own somewhere else, such as `/etc/ssl/capiflow`, and let the user `capiflow` read it.

The links that capiflow writes, such as those of an approval, begin with `https://` and the name in `public_host`. Without that setting, they begin with the address where an administrator opens the panel.

## Database

capiflow keeps its data in a file of its own, with SQLite, and you do not have to look after it. You can use a PostgreSQL or MySQL server of yours instead. Choose before you create the first account, because nothing moves the data from one to the other.

| Setting | Default | What to write |
|---|---|---|
| `db.driver` | `sqlite` | `sqlite`, `postgres` or `mysql` |
| `db.dsn` | empty | `postgres://USER:PASSWORD@HOST:5432/NAME` or `USER:PASSWORD@tcp(HOST:3306)/NAME?parseTime=true` |

The rows of your [tables](tables.md) stay in files on the server in any case.

## Limits

| Setting | Default | What it limits |
|---|---|---|
| `workers` | `8` | How many runs go on at the same time. The others wait their turn |
| `exec.timeout` | `30m` | How long one run may work. The time when all of it waits, for a person or for a date, does not count |
| `exec.retention_days` | `30` | Days the history of runs is kept |
| `exec.drain_timeout` | `10m` | How long a restart waits for what is running |
| `roles.worker_memory_mb` | `1024` | Memory, in MB, for the steps that only work on data. What asks for more fails, and the server goes on |

In `workers`, `exec.timeout` and `exec.retention_days`, 0 means the default. It does not remove the limit.

## What may connect to your network

Steps and the assistant reach the internet. They do not reach the server itself nor the private network around it, so a mistake in a workflow does not touch your other machines. To let them use a database or a model on your network, name it:

```yaml config
outbound:
  allow: [192.168.1.20]
```

| Setting | Default | What it opens |
|---|---|---|
| `outbound.allow` | none | The addresses, ranges such as `192.168.1.0/24` or names you list |
| `outbound.allow_private` | `false` | With `true`, the whole private network, except the metadata service of a cloud |

When something is refused, the message of the step says `is blocked` and names the address to list.

## The capibox of the server

A capibox runs containers for capiflow. An administrator links the server to one on the screen, in **Settings** → **Server**, as [Use a capibox](capibox.md#link-the-whole-server) shows. These settings do the same from the file, and win over the screen:

| Setting | Default | What to write |
|---|---|---|
| `capibox.url` | empty | The address of its panel, such as `http://127.0.0.1:7171` |
| `capibox.key` | empty | The API key made there. It is a secret: put it in `capiflow.env` |
| `capibox.workspace` | empty | One of its workspaces, when the key opens several |
| `capibox.container` | empty | The name of capiflow's own container, when it runs in one there |
| `docker_host` | the Docker of this server | Where code in other languages runs without a capibox. `tcp://192.0.2.10:2375` is a Docker elsewhere, and empty is none |

## Backups, updates and integrations

| Setting | Default | What it changes |
|---|---|---|
| `backup.schedule` | `0 3 * * *` | When [backups](backups.md) are made: every day at 03:00 |
| `backup.keep` | `7` | How many are kept |
| `backup.dir` | in the data folder | Where they are kept. Another disk is safer |
| `update.check` | `true` | Whether the server looks for [new versions](update.md) |
| `update.auto` | `notify` | `auto` installs them at the time in `update.auto_schedule`, which is every day at 04:00 |
| `modules.source` | the official list | Where the official [integrations](integrations.md) come from |

For backups and automatic updates, what an administrator chooses in **Settings** → **Server** wins over the file.

## Legal texts and the rest

| Setting | Default | What it changes |
|---|---|---|
| `legal.operator` | empty | Who runs this server, shown in its terms of use and privacy notice |
| `legal.contact` | empty | Where people write about their data: an e-mail address or a page |
| `mcp.enabled` | `true` | Whether outside [AI agents](mcp.md) may connect |
| `allowed_env` | none | Variables of the server that workflows may read |
| `log.level` | `info` | `debug` writes more in the log |

Fill in the two legal ones when other people have accounts. The texts are at `/legal/terms` and `/legal/privacy` on your server.

## What is not in the file

There is no setting for sending mail, because the server sends none by itself. An invitation is a link that you send, and a workflow sends e-mail through a [connection](connections.md). [AI models](models.md) and people are added on the screen.

## When the file has a mistake

```text
/opt/capiflow/config.yaml: warning: line 2: pubic_host: unknown key; did you mean "public_host"?
/opt/capiflow/config.yaml: error: line 4: exec.timeout: expected a duration such as 30m or 2h, got "ten"
```

A warning is something the server ignores, such as a name that does not exist. An error keeps the server from starting, so `sudo capiflow local restart` shows it and leaves capiflow running as it was. If the server does not start for another reason, `sudo capiflow local logs` says why.
