# The panel of capiflow

What a browser shows: a SvelteKit app built into static files, which the Go
program embeds (`internal/ui`) and serves. It talks to the server only through
`/api/v1`. How a screen is written and checked is in
[docs/development.md](../../../docs/development.md).

Only `bun` is used (never node, npm or npx):

```sh
bun install
bun run dev        # http://localhost:5173, against the server at http://127.0.0.1:7272
CAPIFLOW_API=http://127.0.0.1:7999 bun run dev   # against another one

bun run check      # types
bun test src       # unit tests
bun run build      # what the program embeds

# The panel in a browser, against a server of its own (e2e/serve.sh):
CAPIFLOW_BIN=../../../dist/capiflow bun run e2e

# The pictures, each from a server of its own:
CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/guide.mjs   # of the user guide (static/guide)
CAPIFLOW_BIN=../../../dist/capiflow bun screenshots/shots.mjs   # of the README (docs/images)
```
