# AGENTS.md

Entry point for any agent (Claude Code, Claude Cowork, Cursor, Copilot,
Aider, …) working on this project.

## TL;DR for a fresh agent

1. Read [`.agents/rules/`](./.agents/rules/) (eco-design, accessibility,
   code-style, testing, generated-code, spec-fidelity) **before touching
   any code**. These rules are
   non-negotiable.
2. The public roadmap is [`docs/ROADMAP.md`](./docs/ROADMAP.md) and the
   spec coverage matrix is [`docs/SPEC_COMPLIANCE.md`](./docs/SPEC_COMPLIANCE.md).
   The maintainer's `Plan.md` (gitignored, local only) holds the long-form
   decision history when present.
3. Before pushing, run the full gate of
   [`testing.md`](./.agents/rules/testing.md): `go test -race ./...`,
   `make vet lint dist hurl perf agents`, `golangci-lint run`, no diff under
   `examples/generated/`.
4. All committed text is in **English** (see Language rule below).

## Hard rules, read before doing anything

### Language

**All project documentation is written in English.** This includes
`README.md`, `Plan.md`, every file under `.agents/rules/`, this file,
inline Markdown in code, and every new doc added going forward. Reason:
open source Apache 2.0 project aiming for ecosystem adoption, French
docs would silently exclude most contributors. Code, identifiers, and
comments were already English; this just aligns the docs with that.

Conversations with the user may happen in any language, only **what
gets committed to the repo** must be English.

### Project-specific rules

Non-negotiable rules live in [`.agents/rules/`](./.agents/rules/):

- [`eco-design.md`](./.agents/rules/eco-design.md), eco-design
  constraints (minimise resources, requests, dependencies). **Hard
  example**: fonts are limited to `sans` / `serif` / `mono` system
  stacks; Google Fonts and `@font-face` are forbidden.
- [`accessibility.md`](./.agents/rules/accessibility.md), WCAG 2.2 AA
  target, semantic HTML, contrast checks. **Hard example**: every
  built-in theme must pass every pair of `criticalPairs` in
  `internal/theme/theme.go` (4.5:1 for text, 3:1 for UI), enforced by
  `theme.Audit()` + tests.
- [`code-style.md`](./.agents/rules/code-style.md), Go conventions,
  comments policy (default: no comments), tests, git.
- [`testing.md`](./.agents/rules/testing.md), verification before a
  change is done: full local gate, unchanged `examples/generated/`,
  generated files parsed by Hurl and k6, mock runs.
- [`generated-code.md`](./.agents/rules/generated-code.md), the Arazzo
  document is untrusted input: escaping, identifier collisions, paths,
  no network by default, hostile-input tests.
- [`spec-fidelity.md`](./.agents/rules/spec-fidelity.md), cite the spec,
  document gaps in `docs/SPEC_COMPLIANCE.md`, degrade visibly.

Project skills live in [`.agents/skills/`](./.agents/skills/):
`releasing` (cut a `vX.Y.Z` release), `checking-docs-before-release`
(execute or grep every documented fact) and `resolving-issues` (take a
GitHub issue from tests first to a draft PR, driving the subagents of
[`.agents/agents/`](./.agents/agents/): `issue-test-writer`,
`go-implementer`, `go-quality-reviewer`, `relevance-reviewer`,
`docs-consistency-reviewer`).

Read these **before** implementing anything touching HTML output,
templates, themes, generators, the linter, or external dependencies.

## Project context

### What it is

`arazzo-maestro` is a Go CLI that turns
[Arazzo](https://spec.openapis.org/arazzo/latest.html) workflow YAML
specifications into:

- structured validation findings (`lint` subcommand)
- standalone HTML pages, Mermaid flowcharts or agent-facing Markdown, per workflow, or MCP tool definitions per document (`view` subcommand, `--format html|mermaid|markdown|mcp`)
- runnable tests: end-to-end (`test gen e2e` / `test run e2e`, Hurl)
  and load/performance (`test gen perf`, k6)

Originally a Python POC (now removed), migrated to Go in May 2026.

### Stack

- **Go 1.26+** (no cgo; see `go.mod` for the exact version)
- [`spf13/cobra`](https://github.com/spf13/cobra), CLI framework
- [`gopkg.in/yaml.v3`](https://pkg.go.dev/gopkg.in/yaml.v3), YAML parsing
  with `yaml.Node` (we walk the tree manually to preserve insertion
  order of `outputs` blocks)
- [`santhosh-tekuri/jsonschema/v5`](https://github.com/santhosh-tekuri/jsonschema), 
  pure-Go JSON Schema validator (first pass of the linter)
- [`pb33f/libopenapi`](https://github.com/pb33f/libopenapi), pure-Go
  OpenAPI parser used by `internal/oasresolver` to resolve
  `operationId` → `(method, path, server, parameters)` for the
  cross-file linter pass and both test generators (adopted in #28).
  Sources are local files by default; HTTPS sources need the opt-in
  `--allow-remote` (#106)
- Stdlib `html/template` for HTML rendering
- Stdlib `embed` for templates + JSON Schema + built-in themes
- Tailwind CSS v3, the classes the templates use extracted by `make css`
  (standalone CLI, only needed to regenerate) and embedded: rendered
  pages make no network request (eco-design rule R8)

No JS framework. No Node. No cgo. No Python. (The one exception is the
documentation site under `website/`, Astro Starlight built in the Pages
workflow only; the CLI, its tests and its Docker image never touch it.)

### Repository layout

```
cmd/arazzo-maestro/          CLI entry point (Cobra)
internal/
├── model/                   Pure data types
├── parser/                  YAML → model.ArazzoDocument
├── linter/                  Three-pass validator:
│   ├── schema.go            JSON Schema (official OAI, embedded)
│   ├── linter.go            Semantic rules (uniqueness, $steps refs)
│   ├── crossfile.go         sourceDescriptions checks (operationId
│   │                        exists?), built on internal/oasresolver
│   ├── asyncapi.go          Local AsyncAPI 3.x sources: operations,
│   │                        channels, action match
│   └── schemas/arazzo-1.{0,1}.json  Official schemas, picked by version
├── oasresolver/             OpenAPI source loader (pb33f/libopenapi):
│                            operationId → method/path/server/params,
│                            security → credentials for the generators;
│                            local files, HTTPS behind --allow-remote
├── expr/                    Arazzo runtime-expression parser shared by
│                            the generators, payload and oasresolver
├── payload/                 requestBody contentType + replacements
├── hurlgen/                 model.Workflow + oasresolver → .hurl e2e
│                            tests ([Captures], [Asserts], {{baseUrl}})
├── k6gen/                   model.Workflow + oasresolver → .k6.js perf
│                            tests (http.request, check, BASE_URL or
│                            BASE_URL_<source> env)
├── theme/                   Theme registry, validation, WCAG audit
│   └── themes/builtin.yml   Built-in maestro (default), maestro-linen, light, dark, pb33f themes
├── renderer/                model + theme → standalone HTML
│   └── templates/           workflow.html + index.html + tailwind.css (embedded)
├── mermaidgen/              model.Workflow → Mermaid flowchart (.mmd)
├── mdgen/                   model.Workflow + oasresolver → agent-facing
│                            Markdown (.md)
└── mcpgen/                  model → MCP tool definitions (.mcp-tools.json)
examples/                    Naming convention:
├── *.arazzo.yaml            Arazzo workflow files (auto-picked by `make dist` / `make lint`)
├── *.yaml                   OpenAPI contracts referenced by sourceDescriptions[].url
│
├── shop.arazzo.yaml         Sample Arazzo, happy path + onFailure retry
├── shop-openapi.yaml        OpenAPI contract for shop.arazzo.yaml (Vacuum 100/100)
├── checkout-branching.arazzo.yaml   Sample Arazzo, onSuccess/onFailure goto branching
├── checkout-branching-api.yaml      OpenAPI contract for checkout-branching.arazzo.yaml
├── auth.arazzo.yaml         Sample Arazzo, login token chained into authenticated calls
├── auth-api.yaml            OpenAPI contract for auth.arazzo.yaml
├── order-events.arazzo.yaml Sample Arazzo 1.1, HTTP calls + AsyncAPI send/receive steps
├── order-events-api.yaml    OpenAPI contract for order-events.arazzo.yaml
├── order-events-asyncapi.yaml  AsyncAPI 3.0 contract for order-events.arazzo.yaml
├── travel.arazzo.yaml       Sample Arazzo, two OpenAPI sources on their own hosts
├── travel-flights-api.yaml  OpenAPI contract (flights) for travel.arazzo.yaml
├── travel-hotels-api.yaml   OpenAPI contract (hotels) for travel.arazzo.yaml
└── generated/               `make hurl` / `make perf` / `make agents` output (checked in)
docs/                        Guides: GETTING_STARTED, CLI,
                             TEST_GENERATION, RECIPES, SPEC_COMPLIANCE,
                             ROADMAP (all but ROADMAP published under /docs/)
mocking/                     Local Microcks mock server for the examples
website/                     Documentation site (Astro Starlight, served
                             under /docs/); `make site`. Its pages are the
                             docs/ guides, copied at build time: edit docs/
.agents/rules/               Non-negotiable rules (see above)
.agents/skills/              Project skills: releasing, docs check, resolving-issues
.agents/agents/              Subagents driven by the resolving-issues skill
themes.yml.example           Annotated theme template
Makefile                     `make help` lists targets
Plan.md                      Maintainer working notes (gitignored, local only)
LICENSE                      Apache 2.0
```

**Adding a new example**: name it `examples/<something>.arazzo.yaml`.
The Makefile's `dist` and `lint` targets glob `examples/*.arazzo.yaml`
and pick it up automatically, no changes needed elsewhere.

Dependency graph (no cycles): `model` → ∅, `expr` → ∅, `theme` → ∅,
`parser` → `model`, `payload` → `expr` + `model`,
`oasresolver` → `expr` + `model` + libopenapi,
`linter` → `parser` + `model` + `oasresolver`,
`hurlgen` / `k6gen` → `expr` + `model` + `oasresolver` + `payload`,
`renderer` → `model` + `oasresolver` + `theme`,
`mermaidgen` → `model` + `oasresolver`,
`mdgen` → `model` + `oasresolver`, `mcpgen` → `model`,
`cmd` → all.

### State as of 2026-12-23

| Area | Status | Where |
|---|---|---|
| Parser (YAML → model, ordered outputs) | ✅ done | `internal/parser/` |
| Renderer (HTML output) | ✅ done | `internal/renderer/` |
| Mermaid output (`view --format mermaid`) | ✅ done | `internal/mermaidgen/` |
| Agent-facing Markdown (`view --format markdown`) + `llms.txt` index | ✅ done (#184, #185) | `internal/mdgen/` |
| MCP tool definitions (`view --format mcp`) | ✅ done (#186) | `internal/mcpgen/` |
| CLI (`lint`, `view`, `test`) | ✅ done | `cmd/arazzo-maestro/` |
| Theme system (maestro default, maestro-linen, light, dark, pb33f, user `themes.yml`, WCAG audit) | ✅ done | `internal/theme/` |
| Linter pass 1: JSON Schema | ✅ done | `internal/linter/schema.go` |
| Linter pass 2: semantic rules | ✅ done | `internal/linter/linter.go` |
| Linter pass 3: cross-file (operationId in OpenAPI) | ✅ done | `internal/linter/crossfile.go` |
| OpenAPI source resolution (libopenapi) | ✅ done (#28) | `internal/oasresolver/` |
| HTTPS sources (opt-in `--allow-remote`) | ✅ done (#106) | `internal/oasresolver/remote.go` |
| Test gen: e2e → Hurl (`test gen/run e2e`) | ✅ done (#21, merged) | `internal/hurlgen/` |
| Test gen: perf → k6 (`test gen perf`) | ✅ done (#22, merged) | `internal/k6gen/` |
| Success criteria → Hurl asserts / k6 checks (incl. `&&`, regex, jsonpath), self-retry → polling | ✅ done (#132, #148) | `internal/expr/condition.go`, `Step.SelfRetry` |
| One base URL per OpenAPI source (multi-API workflows) | ✅ done (#128) | `oasresolver.WorkflowSources`, `hurlgen.BaseURLVars` |
| Official Arazzo 1.1 schema for 1.1 documents | ✅ done (#150) | `internal/linter/schema.go` |
| Credentials from OpenAPI `securitySchemes` in generated tests | ✅ done (#152) | `internal/oasresolver/security.go` |
| AsyncAPI steps (Arazzo 1.1): lint + render | ✅ done (#127); lint resolves local AsyncAPI 3.x documents (#75); message tests not yet | `internal/linter/`, `internal/renderer/` |
| Hostile-input hardening (generated tests escaped, stricter lint of parameters and inputs, escaped CLI output, resource caps, clean Ctrl-C) | ✅ done (#197, #200, #208, #209, #210, #211) | `internal/hurlgen/`, `internal/k6gen/`, `internal/linter/`, `internal/parser/`, `cmd/arazzo-maestro/` |
| Test coverage | ✅ ≥80 % on every package | `*_test.go` |
| README | ✅ done, with a visual preview section | `README.md` |
| CI (GitHub Actions) | ✅ done | `.github/workflows/ci.yml` |
| Releases (goreleaser, cosign-signed, SBOM) | ✅ shipped (latest v0.9.0) | `.github/workflows/release.yml` |
| OpenSSF Best Practices badge | ✅ `passing` since 2026-12-23 (project 12929) | `docs/ROADMAP.md` |
| Banner / screenshots / landing page | ✅ `docs/banner-full.webp`, `docs/screenshots/`, landing page `docs/index.html` published by `pages.yml` | `docs/` |

See [`docs/ROADMAP.md`](./docs/ROADMAP.md) for the full list of done and
planned items.

## Useful commands

A Makefile codifies the everyday commands. Glob targets (`lint`,
`dist`) iterate over **every** `examples/*.arazzo.yaml`, so adding a
new example requires no command change.

```sh
make help                            # list available targets
make build                           # build bin/arazzo-maestro
make test                            # go test ./...
make vet                             # go vet ./...
make hooks                           # install the pre-push hook that offers to run the tests
make lint                            # arazzo-maestro lint examples/*.arazzo.yaml
make dist                            # render every example into dist/<example>/{maestro,maestro-linen,light,dark,pb33f}/
make integration                     # run the integration tests and parse examples/generated/ with the real hurl and k6
make css TAILWIND=<path>             # regenerate the embedded Tailwind CSS after a template changes its classes
make site                            # build the documentation site (website/, needs Node) into website/dist/
make landing-check                   # fail when docs lag behind the latest release or go.mod
make adopters-check                  # fail when the ADOPTERS.md table breaks its format
make hurl                            # generate Hurl e2e tests under examples/generated/e2e/hurl/
make perf                            # generate k6 perf tests under examples/generated/perf/k6/
make agents                          # generate agent-facing Markdown and MCP tools under examples/generated/agents/
make clean                           # rm -rf dist bin examples/generated

# One-off invocations still work:
go test -cover ./...                                        # coverage per package
go run ./cmd/arazzo-maestro view --list-themes              # list available themes
go run ./cmd/arazzo-maestro lint examples/shop.arazzo.yaml  # lint a single file
go mod tidy                                                 # keep go.mod clean
```

## Verification before declaring a change done

- The gate of [`testing.md`](./.agents/rules/testing.md) passes
  (V1, V2), with `make lint` printing `OK` for every example
- Spot-check that at least one `dist/<example>/light/index.html` opens
  in a browser
- If you touched a theme: `theme.Audit()` produces no warnings on
  built-ins (covered by `TestBuiltinThemesPassWCAG`)
- If you touched the linter: all linter tests still pass

## Common pitfalls, don't do this

- ❌ **Don't add a Google Font**: violates eco-design R1/R2 (see rule)
- ❌ **Don't shell out to a Node-based validator**: kills our
  `FROM scratch` Docker promise, kills our positioning
- ❌ **Don't add cgo**: breaks cross-compilation, see eco-design R6
- ❌ **Don't replace Tailwind classes with inline styles** for theming
, we use CSS custom properties driven by the theme; layout classes
  stay Tailwind
- ❌ **Don't loosen the JSON Schema strictness**: the 1.0 schema runs
  unmodified; the 1.1 overrides are listed in `docs/SPEC_COMPLIANCE.md`,
  each tied to the spec text or an upstream issue, and nothing else
- ❌ **Don't add a flag to the linter for "skip cross-file"** unless
  asked, the current design is deliberately all-on (decision recorded
  in the maintainer's local Plan.md)
- ❌ **Don't change the rendered page silently**: any change to the
  default (`maestro`) or `light` output of `examples/shop.arazzo.yaml` must
  be deliberate and reviewed: there is no byte-for-byte golden test, so
  render from main and from the branch and compare (screenshots or HTML
  diff). The same applies to
  `--layout`: portrait is the default and its output must stay
  byte-identical; `landscape` is strictly opt-in (adds a body class +
  scoped CSS, no portrait change)

## When in doubt

1. Re-read the relevant rule in `.agents/rules/`
2. Check `docs/ROADMAP.md`, `docs/SPEC_COMPLIANCE.md` and, when present, the local `Plan.md` for prior context on the topic
3. If a rule blocks a user request, **flag the conflict** in the
   conversation before acting, never silently bypass a rule
4. If no rule covers the topic and the decision has impact, ask
   before deciding

## Reporting back

When you finish a task, report:

- What you changed (files + brief reason)
- Whether the gate of [`testing.md`](./.agents/rules/testing.md) is
  clean, and which of its optional checks (V3 to V7) you ran
- Anything you noticed but didn't fix (so the user / next agent can
  pick it up)
