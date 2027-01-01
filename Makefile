WEB     := internal/ui/web
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X github.com/capikit/capiflow/internal/app.Version=$(VERSION)

.PHONY: build web backend release new-key sign-release modules sign-modules dev dev-web test cover race e2e check

build: web backend ## the panel, then the single binary in dist/capiflow

web:
	cd $(WEB) && bun install --frozen-lockfile && bun run build
	go run github.com/capikit/release/cmd/pack $(WEB)/build

backend:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/capiflow .

# Release binaries for Linux (amd64, arm64), named as the installer and the
# updater expect (capiflow_linux_<arch>), plus SHA256SUMS. Run `make web` first.
# -buildvcs=false: the version's tag is made after GitHub builds it, and Go
# would write in the binary whether the tag is there (make sign-release compares).
# Other targets build too: make release PLATFORMS="darwin/arm64 windows/amd64".
PLATFORMS ?= linux/amd64 linux/arm64
release:
	mkdir -p dist/release
	: > dist/release/SHA256SUMS
	for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		name=capiflow_$${os}_$${arch}$$ext; echo "building $$name"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o dist/release/$$name . || exit 1; \
		(cd dist/release && sha256sum $$name >> SHA256SUMS); \
	done

# Makes the key that signs the releases, only once.
new-key:
	@go run ./tools/release new-key

# Signs a published release after building the same files here (only who has the
# release key): make sign-release VERSION=v1.2.3. The version is said by who
# signs, and is never the one that git describes.
sign-release:
ifeq ($(origin VERSION),file)
	@echo 'Say which version to sign: make sign-release VERSION=v1.2.3' >&2; exit 1
else
	@go run ./tools/release sign '$(VERSION)'
endif

# After changing an official module and its version: records the new version.
modules:
	go run ./tools/modules note

# Signs and publishes the official modules of main (only who has the release key).
sign-modules:
	@go run ./tools/release modules

dev: ## the server on :7272 (`make dev-web` in another terminal reloads the panel as it changes, on :5173)
	@test -n "$$CAPIFLOW_MASTER_KEY$$CAPIFLOW_MASTER_KEY_FILE" || { echo "Set CAPIFLOW_MASTER_KEY first (generate one with: go run . local keygen)"; exit 1; }
	go run . local run

dev-web:
	cd $(WEB) && bun run dev

test:
	go test ./...

# The coverage rule (AGENTS.md): 85% of what this branch changes against
# origin/main, and a total not below .coverage-baseline.
cover:
	go test -coverpkg=./... -coverprofile=cover.out ./...
	go run github.com/capikit/checks/cmd/covercheck -profile cover.out -base origin/main

# The race detector, on the packages that do several things at a time.
race:
	go test -race ./internal/agent ./internal/app ./internal/autodeploy ./internal/backup ./internal/engine ./internal/eventbus \
		./internal/oauthconn ./internal/rolelink ./internal/room ./internal/scheduler ./internal/serverbox ./internal/sites

# Browser tests on a throwaway server built from this tree.
e2e: build
	cd $(WEB) && CAPIFLOW_BIN=$(CURDIR)/dist/capiflow bun run e2e

# The quick checks. scripts/battery.sh runs all that CI runs.
check: test
	go vet ./...
	cd $(WEB) && bun run check
