# Modules

A module brings the steps, the connections and the triggers of one service, in a folder that capiflow loads while it runs. Begin with [Write an integration](guide/write-an-integration.md): it makes a whole one, tries it on a server and shares it. This page has everything else that a module can say, and how the official ones are kept.

What goes in a module, and what goes in the program, is in [Steps](nodes.md#in-the-program-or-in-a-module).

## The folder

| File | What it is |
|---|---|
| `module.yaml` | The module: what it is, what it reaches, its connections, steps and triggers |
| `*.js` | Scripts, for what one request cannot do |
| `icon.svg`, `icon-dark.svg` | The logo |
| `locales/pt-BR.json`, `locales/es.json` | Its texts in the other languages of the panel |
| `testdata/samples.json` | What the tests of an official module use |

Only `.yaml`, `.js`, `.json`, `.md`, `.svg`, `.txt` and `LICENSE` files are taken, up to 2 MB each, 500 files and 20 MB in all. So a module never brings a program.

## The keys of `module.yaml`

A key that does not exist is refused, so a typing mistake shows when the module is checked, and not when it runs.

| Key | Meaning |
|---|---|
| `module` | Its name for programs, 2 to 40 lowercase letters, digits and dashes. Every type begins with it, such as `loyalty.findCard`. It cannot be the beginning of a step of capiflow, such as `http` or `table`, nor the name of an official module |
| `version` | Raised with each change |
| `needs` | The oldest capiflow that runs this version, such as `0.2.0` |
| `name`, `description`, `license` | What people read before they install it |
| `product` | The service. The panel puts all its steps together. The name of the module, when left out |
| `icon`, `iconDark` | [The logo](#the-logo) |
| `hosts` | The only names it can call: `api.example.com`, or `*.example.com` for all those under it |
| `credentials` | Its types of connection |
| `nodes`, `triggers` | Its steps, and its ways to start a workflow |

A step (`nodes`) has these:

| Key | Meaning |
|---|---|
| `type`, `displayName`, `description` | As in a step of capiflow |
| `category`, `icon` | Where the panel shows it, and a line icon for when the module has no logo |
| `risk` | `read`, `write` or `destructive`. Left out, it is `write` |
| `credential` | The name of one of `credentials` |
| `params` | Its settings, with the same names and types as in [a step of capiflow](nodes.md#what-the-description-says): `showIf`, `options`, `multiline`, `advanced`, `secret` and the others |
| `request` or `script` | What it does: one of the two |
| `maxMinutes` | How long a script may take, up to 1440. Left out, 5 minutes |
| `agentHints` | How to use it, only for AI models |

`as` gives a step or a connection a full name of its own. Only an official module may use it, when it took the place of something that was in the program.

## Requests

```yaml
request:
  method: GET
  url: "https://api.example.com/repos/{{ params.repo }}/issues"
  headers: {Authorization: "Bearer {{ credential.token }}"}
  query: {state: "{{ params.state }}"}
  output: "{{ response.body.map(i => ({ number: i.number, title: i.title })) }}"
```

- A text that is a single `{{ }}` keeps its type, so a number stays a number in the body.
- What comes out empty is left out of the headers, the query and the body, so an optional setting needs no care.
- An object in `body` is sent as JSON. A text is sent as it is, with the `Content-Type` that `headers` gives: `$h.form({...})` writes the body of a form.
- Without `output`, the step gives the body of the answer. A list becomes one item for each element.
- An answer of 400 or more fails the step, with its code and the beginning of what it said.

## Scripts

A script defines `execute(input)`, and runs once for each item. `input` has `json` (the item), `params`, `credential` and `step`, the type of the step, for when several share a file. What it returns becomes the items: an object is one, a list is many.

It has JavaScript and these, and nothing else of the server:

| | |
|---|---|
| `http.request({method, url, headers, query, body})` | Gives `{status, headers, body}`, with `body` already read when it is JSON. `text: true` leaves it as text, and `maxBytes` keeps only the beginning of a long one |
| `sleep(seconds)` | Waits, to ask again later whether a long work is done. Set `maxMinutes` too |
| `console.log(...)` | Writes in the record of the run |
| `$h` | The same helpers as in the fields of a step: `base64`, `sha256`, `hmacSha256`, `form`, `uuid`, `formatDate` and others |

## Connections

`fields` are what the connection asks for, like the settings of a step. With `secret: true` the value is sealed and never shown again.

### A server of the person's own

Some products run on a server of the person, whose address the module cannot know. The connection asks for it, and `hostFrom` names that field:

```yaml
hosts: []
credentials:
  - name: server
    displayName: Jenkins
    hostFrom: url
    skipTLSFrom: insecure
    fields:
      - {name: url, label: Jenkins URL, type: string, required: true}
      - {name: insecure, label: Skip TLS verification, type: boolean, default: false}
```

The steps with this connection may call that server too, at that scheme, name and port, also with plain `http`. `skipTLSFrom` names a field that turns off the check of its certificate, and of no other. A server on a private network has to be in `outbound.allow`, in the settings of the server.

### Sign in to an account

With `oauth`, the person signs in to the service in the browser, and no token is copied:

```yaml
credentials:
  - name: account
    displayName: Example account
    oauth:
      authUrl: https://accounts.example.com/oauth/authorize
      tokenUrl: https://accounts.example.com/oauth/token
      scopes: [files.read, files.write]
      params: {access_type: offline}   # more values for the address of the sign-in
      clientAuth: body                 # where the secret of the client goes: body or header
      help: Create the client under Settings > Developers.
```

capiflow adds the fields for the client of the service, shows the address to register there, and renews the token before it ends. The steps read `credential.accessToken`. `fields` may ask for more, which the two addresses read as `{name}`.

## Triggers that the service calls

Each workflow that begins with such a trigger has an address of its own, `/hooks/m/WORKFLOW-ID`, which the editor shows. It answers while the workflow is published and active, and stays the same when the module changes.

```yaml
triggers:
  - type: orderPaid
    displayName: Order paid
    description: Starts the workflow when an order is paid.
    credential: app
    params:
      - {name: currency, label: Only in these currencies, type: string, placeholder: "USD, EUR"}
    verify:
      query: {mode: hub.mode, token: hub.verify_token, challenge: hub.challenge}
      expectMode: subscribe
      tokenFrom: verifyToken
    signature:
      scheme: hmac-sha256
      header: X-Example-Signature
      prefix: "sha256="
      keyFrom: secret
    events: events.js
    filters:
      - {param: currency, field: currency}
    idField: orderId
    output:
      - {name: orderId, description: the order, sample: ord_123}
      - {name: currency, sample: USD}
```

What capiflow does with a call, in this order:

1. **Limits.** A call has at most 1 MB, and each workflow takes 600 of them a minute.
2. **Handshake.** Some services first ask, with a `GET`, whether the address is yours. `verify` says how: the token has to be the one in the connection, and the challenge goes back. Without `verify`, a `GET` is refused.
3. **Signature**, before anything reads what came. `hmac-sha256` and `hmac-sha1` compare the header with the hash of the body, made with the field `keyFrom` of the connection, in `encoding: hex` or `base64`. `token` compares the header with the field itself. `none` is for a service that signs nothing, and has to be written. A connection without the key refuses every call.
4. **Events.** `execute({body, query, params})` gives a list of flat objects. It cannot make requests, and has 2 seconds, 500 events and 64 KB for each.
5. **Filters** keep the events whose `field` is one of the values in the setting `param`, separated by commas. Left empty, all are kept.
6. **Repeated ones.** An event whose `idField` was seen in the last 8 days starts nothing, so it does no harm when the service tries again. It can be a list of fields.
7. **Runs.** Each event starts one, in the queue, and the call is answered at once with how many were `received`, `started`, `duplicates` and `filtered`.

A test run of the draft gets the event made of the samples in `output`, so the next steps can be written before the service calls.

## Triggers that ask for news

For a service that does not call, `poll` names a script that asks it. It takes the place of `signature`, `verify`, `events`, `filters` and `idField`:

```js
function execute(input) {
  // input: { params, credential, state, wait, test }
  // gives a list of { event, state }
}
```

- While the workflow is active, it runs again soon after it ends, and 10 seconds after one that failed. It may hold a request open for `wait` seconds, so that news arrive at once.
- Each `event` starts one run. `state` is what to remember after it, and the next check receives the last one. It is saved before the run starts, so an event is never handled twice.
- The first time `state` is `null`: give only where the news are now. What comes with it starts nothing.
- In a test run `test` is true: give the newest event that is waiting, and leave it there.

The module `telegram` is an example.

## What it can reach

A module calls only its `hosts`, over HTTPS, and the server in its connection. A redirect to another place is refused, and so is a private address that the settings of the server did not open. Each request has 60 seconds and 8 MB of answer. An error names the server and never the whole address, which may have a secret in it.

## The logo

`icon` is a `.svg` file of the folder, up to 64 KB, and `iconDark` another one for when the first does not read on a dark background. It holds only a drawing: what has a script, an animation, or anything that comes from an address is refused.

Without a file, `icon` is one of the panel's own: `banknote`, `bell`, `calendar`, `chart-line`, `cloud`, `database`, `file-text`, `git-pull-request`, `puzzle`, `shopping-cart`, `users`, or one that the steps of capiflow use, such as `globe`, `mail`, `send` or `server`.

## The languages

The texts are in English in `module.yaml`. `locales/pt-BR.json` and `locales/es.json` have the others, each a list of `"English text": "translation"`. A text without one shows in English. A module translates only its own texts.

## The official modules

They are in [`modules/`](../modules), one folder each, and not inside the program. A server downloads those it uses. A signed list, `catalog.signed`, says what is official: each module, each version, and the digest of its files. A server looks for a new list when it starts and every 12 hours, never takes one older than what it has, and compares what it downloads with it.

To change one:

1. Edit its folder and raise `version`, because a version that was published never changes. Set `needs` when it uses something that only a newer capiflow has.
2. Give `testdata/samples.json` an example of what you changed.
3. Run `make modules`, which writes the new digest in `modules/versions.json`. A test fails until it is done.
4. `go run ./scripts/modules dev DIR` signs all of them with a key made for the occasion, and prints the two settings that make a scratch server take them from `DIR`.

They reach servers when the owner of the releases runs [`make sign-modules`](development.md#releases).

`go test ./internal/modules` runs every step and every trigger with made-up answers: a step has to build its request, call only its `hosts` and send the secret, and a trigger has to refuse a call without its signature. A sample gives a step its settings and says what must come out:

```json
{
  "findCard": {
    "params": {"email": "ana@example.com"},
    "answers": [{"cards": [{"id": "card_1", "holder": "Ana Lima", "points": 40}]}],
    "sent": ["ana@example.com"],
    "expect": [{"card": "card_1", "name": "Ana Lima", "points": 40}]
  }
}
```

A trigger's has `params`, `body` and `expect`, the events. Give one to each step that does more than pass on an answer. `go test ./internal/app` fails while a text has no translation, except the names of products.
