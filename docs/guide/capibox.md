# Use a capibox

capibox is a program of the same family as capiflow, which runs containers on a server and looks after them. A container is a program packed with all it needs to work, apart from the others. This page says when you need a capibox, how to connect one and what your workflows can do with it.

It is free, and [its own pages](https://github.com/capikit/capibox) show how to install it. It can be on the same server as capiflow or on another one.

## When you need one

Workflows, tables, apps, the assistant and code in JavaScript work without a capibox. These need one:

| What you want | What the capibox does |
|---|---|
| Code in Python, Go or another language, in the step **Code** | Runs it in a container made for it. Docker, on the server of capiflow, does the same |
| Each change of a program's code put to work by itself | Builds the new version and changes the container: see [Deploy from git](deploy-from-git.md) |
| A program that runs in the middle of a workflow, such as one that converts a file | Runs it to its end and gives back what it wrote |
| A video in an app | Keeps it in a volume, a folder that stays when a program is replaced |
| HTTPS at the addresses of your apps, when capiflow itself runs in a container | Receives the visits and makes the certificates |

## Connect a workspace

1. In the panel of the capibox, open `Settings`, `My account`, `API keys`. Write a name, such as `capiflow`, choose `Terminal and REST API` and press `New key`. Copy the key: it is shown only once.
2. In capiflow, open **Connections** and choose **New connection**.
3. In **Type**, choose **capibox**. In **Name**, write something you will recognise, such as `Office server`.
4. In **Address**, write the address where you open the panel of the capibox, such as `https://capibox.example.com` or `http://192.0.2.10:7171`.
5. Paste the key in **API key**. Fill in **Workspace** only when the key opens more than one workspace there.
6. Choose **Test**, and then **Save**.

> [!WARNING]
> Whoever edits workflows here can do in the capibox what the key can do there. In the capibox, invite an account only for this, as an editor of one workspace, and make the key while signed in as that account.

capiflow does not reach private networks until an administrator lets it. When the test says `is blocked`, the address of the capibox has to be in `outbound.allow`: see [Settings of the server](configure.md#what-may-connect-to-your-network).

## What a workflow can do there

These steps are under **Containers and servers** when you add a step:

| Step | What it does |
|---|---|
| **Run a container once** | Starts a container from an image, waits for its end and goes on with what it wrote |
| **Run job** | Runs a job, a container described in the capibox that does a task and ends |
| **Get the code** | Brings the files of a repository to a volume |
| **Build image** | Makes the image of a program from its code, and waits for the result |
| **Act on the capibox** | Restarts a container, takes it back to an earlier version, reads or writes a file of a volume |
| **Apply files** | Makes containers, domains and jobs there, and tables, workflows and apps here, as the files of a repository say |

A step uses the connection you choose in it. When you choose none, it uses the only connection to a capibox that the workspace has. In **Get the code** and **Apply files**, the field **Connection** is for the git host, and the capibox is chosen in **Advanced**.

This workflow runs the job `report` of the capibox every Monday at 7 and sends what it wrote by e-mail:

```yaml
workflow: Monday report
steps:
  - name: Every Monday
    type: trigger.schedule
    with: {mode: cron, cron: "0 7 * * 1", timezone: America/Sao_Paulo}
  - name: Make the report
    type: capibox.job
    connection: Office server
    with: {job: report}
  - name: Send it
    type: email.send
    connection: Shop mailbox
    with:
      to: ana@example.com
      subject: The report of the week
      text: "{{ $json.output }}"
```

If the job fails, the run fails there too, and says why with the last lines the job wrote.

## Link the whole server

There is a second link, which an administrator makes once for the server. It serves capiflow itself, and the steps above never use it. So a person who edits workflows does not get what the administrator can do in that capibox.

| Used for | Connection of the workspace | Link of the server |
|---|---|---|
| The steps of this page | Always | Never |
| Videos in apps | Always | Never |
| Code in other languages | First | When the workspace has no connection to a capibox |
| Addresses of apps | Never | When capiflow runs in a container of that capibox |

1. Open **Settings** → **Server** and go to **capibox**.
2. Fill in **Address** and **API key**, as in a connection.
3. Fill in **capiflow's own container (optional)** only when capiflow runs in a container of that capibox. Write the name of the container. [Share an app](share-an-app.md#https-at-that-address) says what changes.
4. Choose **Test**, and then **Save**.

The page then says which version answers, and where code in other languages runs:

![The card of the capibox in the settings of the server, with its address and a line that says it answers](../../internal/ui/web/static/guide/en/capibox.webp)

The same from a terminal, which asks for the key:

```bash
capiflow admin capibox set https://capibox.example.com
capiflow admin capibox
```

> [!TIP]
> When both programs are on the same server, link it with the address `http://127.0.0.1:7171`. From then on, the connections of the workspaces may use that address too.

## Run capiflow in a capibox

A capibox needs the ports 80 and 443 of its server for its own addresses. To have both programs on one server, run capiflow as a container of the capibox, which then does the HTTPS for capiflow and for each app. These steps use the command `capibox`, signed in to it.

1. Make the [master key](install.md#keep-a-copy-of-the-master-key) with `openssl rand -base64 32 > capiflow.key`, and copy that line to your password manager.
2. Give it to the capibox with `capibox secret create capiflow --data master-key="$(cat capiflow.key)"`.
3. Save the file below as `capiflow.yaml`, with an address of yours in `CAPIFLOW_PUBLIC_HOST`.
4. Run `capibox apply -f capiflow.yaml`, and then `capibox container wait capiflow`. The first time it takes some minutes.
5. Run `capibox container port-forward capiflow 7272`. Open `http://localhost:7272` on your computer and create the first account, before anyone else can. Then press Ctrl+C.
6. Create a DNS record for the name, and run `capibox domain create capiflow.example.com --to capiflow`. From now on, capiflow opens at that address.
7. There, [link the server](#link-the-whole-server). In **Address**, write the one where the panel of the capibox opens, such as `https://capibox.example.com`. In **capiflow's own container (optional)**, write `capiflow`.

```yaml capibox
kind: build
name: capiflow
recipe: |
  from: debian:13-slim
  packages: [ca-certificates, curl, openssl]
  run:
    - curl -fsSL https://raw.githubusercontent.com/capikit/capiflow/main/deploy/install.sh | sh
  cmd: [capiflow, local, run]
---
kind: volume
name: capiflow-data
---
kind: container
name: capiflow
image: local/capiflow
port: 7272
volumes: [capiflow-data:/data]
health: /api/v1/health
env:
  CAPIFLOW_ADDRESS: 0.0.0.0
  CAPIFLOW_DATA_DIR: /data
  CAPIFLOW_PUBLIC_HOST: capiflow.example.com
  CAPIFLOW_TRUSTED_PROXIES: 127.0.0.1
  CAPIFLOW_MASTER_KEY: {secret: capiflow, key: master-key}
```

The button that updates capiflow does nothing in a container. To have a new version, build the image again and restart:

```bash
capibox build run capiflow --no-cache --wait && capibox container restart capiflow
```

## When it does not work

| What you see | What to do |
|---|---|
| **This step needs a capibox**, or `this workspace has no connection to a capibox` | [Connect the workspace](#connect-a-workspace) |
| `this workspace has several connections to a capibox` | Choose one in the step |
| `there is nowhere to run one` | The step has code in another language than JavaScript. Connect a capibox, or ask an administrator to link the server to one |
| `cannot be reached` | The capibox is off, or its address is another one |
| `does not know this API key` | The key was deleted there. Make another, and change it in the connection |
| `the API key of the capibox may not do this` | The role of the account that made the key does not allow it there |
| `reaches several workspaces` | Fill in **Workspace** in the connection |
