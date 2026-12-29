# Deploy from git

Keep the code of a program on GitHub, GitLab, Gitea or Forgejo, and let each push put the new version to work on your server. You set it up once. After that, sending code is all there is to do.

## How it works

A push is what sends your changes to the place where the code is kept, the git host. The host then calls capiflow, and a workflow does the rest in a [capibox](capibox.md), the program that runs your containers:

| Step | What it does |
|---|---|
| **When the code changes** | Receives the call and makes sure it came from your git host |
| **Get the code** | Brings the files of that push to a volume, a folder that the capibox keeps |
| **Apply files** | Reads, in the repository, how the image is made |
| **Build image** | Makes the image, the file with the new version of the program |
| **Apply files**, again | Puts in force what the repository says of the container, its address and the rest |
| **Act on the capibox** | Changes the container to the new image, one copy at a time |

If a step fails, the ones after it do not run, and the version that was working goes on working.

## Before you begin

- The workspace has a connection to a capibox: see [Use a capibox](capibox.md#connect-a-workspace).
- The repository has a Dockerfile, the text file that says how to pack the program.
- Your capiflow has an address that the internet reaches, such as `https://capiflow.example.com`. See [Install it](install.md#give-it-an-address-with-https).
- The `capiflow` command is on your computer and signed in. See [The capiflow command](cli.md).

## 1. Say what runs

Put two files in the repository, in a folder called `deploy`. The first is `deploy/build.yaml`, and says that the image is made from the code in a volume:

```yaml capibox
kind: build
name: shop
context: {volume: shop-code, path: src, dockerfile: Dockerfile}
```

The second is `deploy/shop.yaml`. It says that a container runs that image, and that a domain leads to it:

```yaml capibox
kind: container
name: shop
image: local/shop
port: 8080
---
kind: domain
name: shop.example.com
to: shop
```

From now on these files are where you change the program's settings. To give it more memory or another address, edit the file and push. The pages of the [capibox](https://github.com/capikit/capibox) explain all the fields. The same folder can also hold [tables, workflows and apps](yaml.md) of your workspace.

## 2. Make the workflow

Save this as `delivery.yaml` on your computer and run `capiflow apply -f delivery.yaml`:

```yaml
workflow: Update the shop
steps:
  - name: When the code changes
    type: trigger.git
    with: {provider: github, path: shop-code, branches: main}
  - name: Get the code
    type: git.fetch
    with: {volume: shop-code}
  - name: How the image is made
    type: files.apply
    with:
      repository: "{{ $('Get the code').first().json.repository }}"
      ref: "{{ $('Get the code').first().json.ref }}"
      folder: deploy/build.yaml
  - name: Build image
    type: capibox.build
    with: {build: shop}
  - name: What the repository says
    type: files.apply
    with:
      repository: "{{ $('Get the code').first().json.repository }}"
      ref: "{{ $('Get the code').first().json.ref }}"
      folder: deploy
  - name: Put it to work
    type: capibox.action
    with: {kind: container, name: shop, action: restart}
```

Keep this file out of the folder `deploy`: a workflow does not change itself.

The workflow is created as a draft. Open it on the screen and finish it there:

1. Open the first step. Choose your **Git host**, and write a long password in **Secret**. Copy the password: the git host needs the same one, and calls without it are refused.
2. If the repository is private, open **Get the code** and choose the + beside **Connection**. The type is **Bearer token**, and the token is an access token of your git host that may read this repository. Choose the same connection in the two steps that apply files.
3. If you run the git host yourself, choose it in **Git host** of those three steps too.
4. Choose **Publish**.

> [!NOTE]
> Tables, workflows and apps are changed in the name of whoever published the workflow, with what that person may do. If they leave the workspace, somebody else publishes it again. In the capibox, everything is done with the key of the connection.

## 3. Tell the git host

Open the first step again and copy **Address for the webhook at the git host**. It is the address of your server with `/webhook/` and the path of the step, here `https://capiflow.example.com/webhook/shop-code`. Then, in the page of the repository:

| Git host | Where | What to fill in |
|---|---|---|
| GitHub | `Settings`, `Webhooks`, `Add webhook` | The address in `Payload URL`, `application/json` in `Content type`, and the password in `Secret` |
| GitLab | `Settings`, `Webhooks`, `Add new webhook` | The address in `URL`, the password in `Secret token`, and `Push events` |
| Gitea, Forgejo | `Settings`, `Webhooks`, `Add webhook` | The address in `Target URL`, `application/json`, and the password in `Secret` |

## 4. Send something

Change a line of the program and push it to the branch `main`. In **History**, a run of the workflow appears in a few seconds. When it ends well, the new version is on the air.

The first time takes longer, because the image is built from nothing. The next ones reuse what did not change.

Open the run to see what each **Apply files** did. It lists every thing the files describe, and whether it was created, changed or left as it was.

## What a push can change

Whoever can push to the repository decides what runs in the capibox, and what the tables, workflows and apps of those files are here. Two limits protect you:

- A file gives a program only the passwords you name. Save them in the capibox, as secrets, and write the names of those secrets in **Secrets the files may use**. The key of the connection has to come from an admin of that workspace of the capibox. The passwords themselves never go in the repository.
- Taking a file out of the repository deletes nothing. Delete a container or a domain in the capibox, and a table, a workflow or an app here.

Each **Apply files** checks all its files before it changes anything. If one has a mistake, the step touches nothing, and says which file and why. The version that was working goes on working.

To find such a mistake before the image is made, add one more **Apply files** right after **Get the code**. Give it the folder `deploy` and switch on **Only say what would change**, in **Advanced**.

## When something goes wrong

| What you see | What to do |
|---|---|
| The git host shows an answer 404 | The workflow is not published, or the path in the address is another one |
| The git host shows an answer 401 | The password there is not the one in **Secret** |
| Nothing happens, and the answer says `ignored` | The push was to a branch that is not in **Only these branches** |
| `a private repository answers this way without a token` | Choose a connection in the step |
| **Apply files** fails and names a file | Correct what it says in that file, and push again |
| `does not name that secret among those the files may use` | Write the name of the secret in **Secrets the files may use** and publish again |
| `needs the permission to manage secrets` | The key of the connection is from an editor. Make one with an account that is an admin there |
| **Build image** fails | The message has the last lines of the build. Correct the code or the Dockerfile, and push again |
| `execution timed out` | One run may take 30 minutes, and building took longer. Give runs more time with `exec.timeout`, in the [settings of the server](configure.md#limits) |
| The last step fails | The new version did not start, and the step says why. The one before goes on working |

To go back at once, open the container in the panel of the capibox and go back to the version before. Then undo the change in the code and push again, or the next push brings it back.
