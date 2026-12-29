## What and why

<!-- What changes for the people who use capiflow, and why. -->

## How it was tested

<!-- The tests added: units, the API from end to end, and the panel in a browser (internal/ui/web/e2e) when people see the change. A fix names the test that fails without it. What was tried on a scratch server (never on one in use). -->

<!-- The screens changed: each one used at 1280 px and at 390 px, in the light and in the dark theme. Or "no screen changed". -->

## Docs

<!-- docs/guide (the assistant answers from it), README.md, docs/, the help of the commands, deploy/config.example.yaml and the pictures: what was corrected where this changes what people see or do; or why nothing had to be. -->

## Security

The whole list is in [docs/development.md](https://github.com/capikit/capiflow/blob/main/docs/development.md#security-review). Say what applies and what you looked at; "does not apply" needs a reason.

- [ ] No secret, personal data or detail of a real server in the change, commit messages, comments, docs, test data or error messages
- [ ] A new route has its entry in `reference.go`, loads only what belongs to the workspace, and a read-only key cannot write through it
- [ ] What comes in is checked and has a limit; paths go through `os.Root`; nothing that people write reaches a shell
- [ ] Connections to addresses that people choose go through `internal/netguard`
- [ ] What changes is in the activity log; a security fix has a test that fails without it
- [ ] A new dependency has a permissive licence and a fixed version, checked by its sum

Notes:
