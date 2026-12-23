# Convenience wrapper around go build / go test and the arazzo-maestro
# CLI. The `dist` and `lint` targets glob over every `examples/*.arazzo.yaml`
# so adding a new example file requires no Makefile change.

BIN := bin/arazzo-maestro
ARAZZO_FILES := $(wildcard examples/*.arazzo.yaml)

# Version stamped into the binary. Override with `make build VERSION=0.1.0`
# (or `docker build --build-arg VERSION=…` for the image). Release builds
# get it from the git tag through goreleaser.
VERSION  ?= 0.0.1
LDFLAGS  := -s -w -X main.version=$(VERSION)

# Files the binary depends on. Beyond Go sources, embedded assets
# referenced via //go:embed must trigger a rebuild, otherwise `make
# dist` would silently render with a stale binary.
GO_SOURCES   := $(shell find cmd internal -name '*.go')
EMBED_ASSETS := $(shell find cmd internal -name '*.html' -o -name '*.yml' -o -name '*.json' -o -name '*.css')

# Tailwind v3 standalone CLI (github.com/tailwindlabs/tailwindcss releases,
# v3.4.17), needed only by `make css`: the generated CSS is committed and
# embedded, so building and testing never need it.
TAILWIND ?= tailwindcss

.DEFAULT_GOAL := help

.PHONY: help build test vet lint dist hurl perf agents integration css site clean landing-sync landing-check adopters-check hooks

help: ## Show this help.
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  \033[1m%-10s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

$(BIN): $(GO_SOURCES) $(EMBED_ASSETS) go.mod go.sum
	go build -trimpath -ldflags "$(LDFLAGS)" -o $@ ./cmd/arazzo-maestro

build: $(BIN) ## Build the arazzo-maestro binary.

test: ## Run go test on every package.
	go test ./...

hooks: ## Install the git hook that offers to run the tests before a push.
	install -b -m 755 scripts/pre-push "$$(git rev-parse --git-path hooks)/pre-push"

vet: ## Run go vet on every package.
	go vet ./...

lint: $(BIN) ## Lint every examples/*.arazzo.yaml.
	$(BIN) lint $(ARAZZO_FILES)

dist: $(BIN) ## Render every examples/*.arazzo.yaml in every built-in + user theme under dist/<workflow>/<theme>/.
	@rm -rf dist
	@set -e; themes=$$($(BIN) view --list-themes | awk '{print $$1}'); \
	for f in $(ARAZZO_FILES); do \
		name=$$(basename $$f .arazzo.yaml); \
		echo "→ $$f → dist/$$name/{$$(echo $$themes | tr ' ' ',')}/"; \
		for theme in $$themes; do \
			$(BIN) view $$f -o dist/$$name/$$theme --theme $$theme; \
		done; \
	done

hurl: $(BIN) ## Generate Hurl e2e tests for every examples/*.arazzo.yaml under examples/generated/e2e/hurl/.
	@rm -rf examples/generated/e2e
	@set -e; for f in $(ARAZZO_FILES); do \
		echo "→ $$f"; \
		$(BIN) test gen e2e $$f -o examples/generated; \
	done

perf: $(BIN) ## Generate k6 perf tests for every examples/*.arazzo.yaml under examples/generated/perf/k6/.
	@rm -rf examples/generated/perf
	@set -e; for f in $(ARAZZO_FILES); do \
		echo "→ $$f"; \
		$(BIN) test gen perf $$f -o examples/generated; \
	done

agents: $(BIN) ## Generate agent-facing Markdown and MCP tool definitions for every examples/*.arazzo.yaml under examples/generated/agents/<example>/.
	@rm -rf examples/generated/agents
	@set -e; for f in $(ARAZZO_FILES); do \
		name=$$(basename $$f .arazzo.yaml); \
		echo "→ $$f"; \
		$(BIN) view $$f --format markdown -o examples/generated/agents/$$name; \
		$(BIN) view $$f --format mcp -o examples/generated/agents/$$name; \
	done

integration: ## Run the integration tests and parse examples/generated/ with the real hurl and k6 (versions in docs/TEST_GENERATION.md).
	@for tool in hurl hurlfmt k6; do command -v $$tool >/dev/null || { echo "$$tool not found in PATH"; exit 1; }; done
	go test -count=1 -tags=integration ./cmd/arazzo-maestro/ ./internal/hurlgen/
	@set -e; for f in examples/generated/e2e/hurl/*/*.hurl; do \
		code=0; hurlfmt --check $$f >/dev/null 2>&1 || code=$$?; \
		case $$code in 0|3) ;; *) echo "$$f: hurlfmt exit $$code"; exit 1 ;; esac; \
	done
	@set -e; for f in examples/generated/perf/k6/*/*.k6.js; do k6 inspect $$f >/dev/null; done

css: ## Regenerate the embedded Tailwind CSS from the classes the renderer templates use.
	$(TAILWIND) --content 'internal/renderer/templates/*.html,internal/renderer/renderer.go' --minify -o internal/renderer/templates/tailwind.css

landing-sync: ## Rewrite the release-bound facts of the landing, README, recipes and AGENTS.md from the latest release and go.mod.
	scripts/landing-sync.sh

landing-check: ## Fail when the landing, README, recipes or AGENTS.md lag behind the latest release or go.mod.
	scripts/landing-sync.sh --check

adopters-check: ## Fail when the ADOPTERS.md table breaks its format (columns, links, alphabetical order).
	scripts/check-adopters.sh

site: ## Build the documentation site (website/, needs Node) into website/dist/.
	cd website && npm ci && npm run build

clean: ## Remove dist/, bin/, and examples/generated/.
	rm -rf dist bin examples/generated
