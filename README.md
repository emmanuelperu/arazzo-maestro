<!--
  Repo: https://github.com/emmanuelperu/arazzo-maestro

  Some badges may resolve only after one-time setup:
  - Go Report Card: needs a one-time sign-in on that service.
  - Docker image: published at `ghcr.io/emmanuelperu/arazzo-maestro` (tagged per release, plus `:latest`); can also be built locally via `docker build --build-arg VERSION=<x.y.z> -t arazzo-maestro:<x.y.z> .` (see the Docker recipe in docs/RECIPES.md).
-->

<p align="center">
  <img src="./docs/banner-full.webp" alt="arazzo-maestro banner: an Arazzo workflow stitched as a tapestry, built from YAML and rendered to HTML and PNG. Tagline: validate, render, test your OpenAPI Arazzo workflows, with validator, renderer, functional tests and performance tests" width="480">
</p>

<h1 align="center">arazzo-maestro</h1>

<p align="center">
  <strong>Lint, view and test Arazzo workflows. Single Go binary. Eco-designed. Accessible by default.</strong>
</p>

<p align="center">
  <a href="https://arazzo-maestro.dev/">arazzo-maestro.dev</a> · <a href="https://arazzo-maestro.dev/docs/">Documentation</a>
</p>

<p align="center">
  <a href="https://github.com/emmanuelperu/arazzo-maestro/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/emmanuelperu/arazzo-maestro/ci.yml?label=ci&logo=github"></a>
  <a href="https://goreportcard.com/report/github.com/emmanuelperu/arazzo-maestro"><img alt="Go Report Card" src="https://goreportcard.com/badge/github.com/emmanuelperu/arazzo-maestro"></a>
  <a href="https://pkg.go.dev/github.com/emmanuelperu/arazzo-maestro"><img alt="Go Reference" src="https://pkg.go.dev/badge/github.com/emmanuelperu/arazzo-maestro.svg"></a>
  <a href="https://github.com/emmanuelperu/arazzo-maestro/releases"><img alt="Latest release" src="https://img.shields.io/github/v/release/emmanuelperu/arazzo-maestro?logo=github&sort=semver"></a>
  <a href="https://github.com/emmanuelperu/arazzo-maestro/pkgs/container/arazzo-maestro"><img alt="Docker image" src="https://img.shields.io/badge/docker-FROM%20scratch-2496ED?logo=docker&logoColor=white"></a>
</p>

<p align="center">
  <a href="https://go.dev/dl/"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/emmanuelperu/arazzo-maestro?logo=go"></a>
  <a href="./LICENSE"><img alt="License" src="https://img.shields.io/badge/license-Apache%202.0-blue.svg"></a>
  <a href="./docs/SPEC_COMPLIANCE.md"><img alt="Arazzo" src="https://img.shields.io/badge/arazzo-1.0%20%7C%201.1%20partial-7e22ce"></a>
  <a href="./.agents/rules/accessibility.md"><img alt="WCAG 2.2 AA" src="https://img.shields.io/badge/WCAG-2.2%20AA-047857"></a>
  <a href="./.agents/rules/eco-design.md"><img alt="Eco-design" src="https://img.shields.io/badge/eco--design-by%20rule-2d5016"></a>
  <a href="https://www.bestpractices.dev/projects/12929"><img alt="OpenSSF Best Practices" src="https://www.bestpractices.dev/projects/12929/badge"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/emmanuelperu/arazzo-maestro"><img alt="OpenSSF Scorecard" src="https://api.scorecard.dev/projects/github.com/emmanuelperu/arazzo-maestro/badge"></a>
</p>

<p align="center">
  <a href="https://github.com/emmanuelperu/arazzo-maestro/stargazers"><img alt="Stars" src="https://img.shields.io/github/stars/emmanuelperu/arazzo-maestro?style=social"></a>
  &nbsp;
  <a href="https://github.com/emmanuelperu/arazzo-maestro/commits/main"><img alt="Last commit" src="https://img.shields.io/github/last-commit/emmanuelperu/arazzo-maestro?logo=git&logoColor=white"></a>
  <a href="https://github.com/emmanuelperu/arazzo-maestro/issues"><img alt="Open issues" src="https://img.shields.io/github/issues/emmanuelperu/arazzo-maestro?logo=github"></a>
  <a href="https://github.com/emmanuelperu/arazzo-maestro/pulls"><img alt="Open PRs" src="https://img.shields.io/github/issues-pr/emmanuelperu/arazzo-maestro?logo=github"></a>
</p>

---

## Quick start

```bash
# Install (Go 1.26+)
go install github.com/emmanuelperu/arazzo-maestro/cmd/arazzo-maestro@latest

# Clone the repo for the sample workflows in examples/
git clone https://github.com/emmanuelperu/arazzo-maestro.git && cd arazzo-maestro
```

```console
$ arazzo-maestro lint examples/shop.arazzo.yaml
OK: examples/shop.arazzo.yaml, no issues found

$ arazzo-maestro view examples/shop.arazzo.yaml
wrote dist/happy-path-checkout.html
wrote dist/payment-refused-path.html
wrote dist/index.html

$ arazzo-maestro test gen e2e examples/shop.arazzo.yaml
wrote dist/e2e/hurl/shop/happy-path-checkout.hurl
wrote dist/e2e/hurl/shop/payment-refused-path.hurl
```

Open `dist/index.html` in a browser; run the `.hurl` files with [Hurl](https://hurl.dev) against your API (see [Test generation](https://arazzo-maestro.dev/docs/test-generation/)).

Or with Docker, from the repo root:

```bash
# Build the image locally (~20 MB FROM scratch)
docker build --build-arg VERSION=0.8.0 -t arazzo-maestro:0.8.0 .
# Mount cwd into /work AND set it as workdir, so relative paths
# (e.g. examples/shop.arazzo.yaml, dist/) resolve against your host cwd.
docker run --rm -v "$PWD":/work -w /work arazzo-maestro:0.8.0 \
  view examples/shop.arazzo.yaml
```

## What it does

`arazzo-maestro` is a CLI that turns [Arazzo](https://spec.openapis.org/arazzo/latest.html) workflow specifications into something useful for the rest of your team:

- **`lint`**: validate Arazzo files against the official JSON Schema, internal semantic rules (unique IDs, `$steps` references), and cross-file checks against the referenced OpenAPI contracts and local AsyncAPI 3.x documents.
- **`view`**: generate a standalone HTML page per workflow (or a Mermaid flowchart with `--format mermaid`, agent-facing Markdown with `--format markdown`, or MCP tool definitions with `--format mcp`), no server, no build, no JavaScript framework. Open in any browser, commit to a docs folder, ship to GitHub Pages.
- **`test`**: generate runnable tests from a workflow. End-to-end with `test gen e2e` (Hurl), or generate and run them against an endpoint with an optional HTML report (`test run e2e`); load/performance with `test gen perf` (k6).

```text
*.arazzo.yaml (Arazzo) ────┐                       ┌─►  lint   →  exit 0/1 + structured findings
                           ├──►  arazzo-maestro  ──┼─►  view   →  dist/*.html  (standalone)
*-openapi.yaml / *-api.yaml ┤                       ├─►  test e2e  →  dist/e2e/hurl/<arazzo-name>/*.hurl  (+ run / HTML report)
themes.yml (opt.)        ──┘                       └─►  test perf →  dist/perf/k6/<arazzo-name>/*.k6.js
```

## Why it exists

| Need | What we do | What we don't try to be |
|---|---|---|
| Validate Arazzo files in CI | ✅ Single binary, deterministic, offline. `lint` → exit code + parseable findings | An IDE plugin |
| Share workflows with non-devs | ✅ Standalone HTML, no IDE, no auth | A live editor |
| Cross-file integrity (operationId exists?) | ✅ Reads `sourceDescriptions.url`, indexes operations, validates references | A full OpenAPI validator |
| Turn a workflow into runnable tests | ✅ `test gen/run e2e` emits Hurl files (`{{baseUrl}}`, captures, asserts), runs them, writes an HTML report; `test gen perf` emits k6 scripts | A workflow runtime/orchestrator |
| Eco-designed output | ✅ 0 network requests, system fonts, ~36 kB HTML | A pixel-perfect design system |
| Accessibility-first | ✅ WCAG 2.2 AA contrasts, semantic HTML, `aria-hidden` on decoratives | An a11y testing tool |

See ["What makes us different"](#what-makes-us-different) below for the longer take.

## Visual preview

The repo ships with five demo Arazzo files in [`examples/`](./examples):

- [`shop.arazzo.yaml`](./examples/shop.arazzo.yaml), happy-path checkout + a retry-on-failure path (showcases `onFailure: retry`). References [`shop-openapi.yaml`](./examples/shop-openapi.yaml) (scored 100/100 by [Vacuum](https://quobix.com/vacuum/)).
- [`checkout-branching.arazzo.yaml`](./examples/checkout-branching.arazzo.yaml), single payment step that branches via `onSuccess: goto` / `onFailure: goto` to a confirm or cancel step. References [`checkout-branching-api.yaml`](./examples/checkout-branching-api.yaml).
- [`auth.arazzo.yaml`](./examples/auth.arazzo.yaml), authenticated scenario showing where test data comes from: credentials as run-time inputs, token captured from the login step, order id self-provisioned from the listing. References [`auth-api.yaml`](./examples/auth-api.yaml) (scored 100/100 by Vacuum).
- [`order-events.arazzo.yaml`](./examples/order-events.arazzo.yaml), event-driven checkout mixing HTTP calls with AsyncAPI `send` / `receive` steps tied by a correlation id, then polls the order until it is paid (`onFailure: retry`). References [`order-events-api.yaml`](./examples/order-events-api.yaml) (100/100 by Vacuum) and [`order-events-asyncapi.yaml`](./examples/order-events-asyncapi.yaml); the generated tests skip the message steps.
- [`travel.arazzo.yaml`](./examples/travel.arazzo.yaml), a flight then a hotel booked on two APIs with their own hosts: the generated tests read one base URL per source. References [`travel-flights-api.yaml`](./examples/travel-flights-api.yaml) and [`travel-hotels-api.yaml`](./examples/travel-hotels-api.yaml).

The `happy-path-checkout` workflow rendered by `view`, in the default `maestro` theme and in `maestro-linen` (click to enlarge):

| maestro (default) | maestro-linen |
|---|---|
| [![happy-path-checkout workflow rendered by arazzo-maestro, maestro theme](./docs/screenshots/happy-maestro.webp)](./docs/screenshots/happy-maestro.webp) | [![happy-path-checkout workflow rendered by arazzo-maestro, maestro-linen theme](./docs/screenshots/happy-maestro-linen.webp)](./docs/screenshots/happy-maestro-linen.webp) |

Portrait is the default. `--layout landscape` lays the same workflow out as a horizontal, sideways-scrolling row (START left, steps in between, END right), handy for wide screens and single-slide screenshots:

[![happy-path-checkout workflow rendered by arazzo-maestro in landscape layout](./docs/screenshots/happy-landscape.webp)](./docs/screenshots/happy-landscape.webp)

`--format mermaid` writes one `.mmd` flowchart per workflow instead of HTML: theme-agnostic text that renders inline on GitHub and in IDEs. Success paths are solid, failure paths dotted, retries loop back. `payment-refused-path` from `shop.arazzo.yaml`:

```mermaid
flowchart TD
  wfStart([Start])
  s0["01 add-to-cart<br/>addToCart"]
  s1["02 pay-refused<br/>processPayment"]
  wfEnd([End])
  wfStart --> s0
  s0 --> s1
  s1 --> wfEnd
  s1 -. "retry x2 after 2s" .-> s1
  s1 -. "on failure" .-> wfEnd
```

```bash
# Render every examples/*.arazzo.yaml into dist/<example>/{maestro,maestro-linen,light,dark,pb33f}/
make dist
```

The Makefile iterates over `examples/*.arazzo.yaml`: adding a new file requires no change to the build command.

> 📂 **Try the HTML output locally**: `make dist` renders every example into `dist/<example>/{maestro,maestro-linen,light,dark,pb33f}/` (the directory is gitignored).

## Features

### 🔍 Three-pass linter

1. **JSON Schema**: embedded official OAI Arazzo schemas (1.0 and 1.1, picked by the document's `arazzo` version). Catches types, required fields, enums, formats, regex.
2. **Semantic rules**: uniqueness of `workflowId` / `stepId` (a control character in one is rejected, an id outside the recommended `[A-Za-z0-9_-]+` warned), resolution of `$steps.X.outputs.Y` references, no forward references between steps, duplicate parameters, undeclared `$inputs` names (warning), a warning for an `operationId` step on an `asyncapi` source without `action`.
3. **Cross-file**: loads each `sourceDescriptions[].url` from local disk (or over HTTPS with the opt-in `--allow-remote`), indexes operations, validates that every step reference (`operationId`, short form or qualified `$sourceDescriptions.<name>.<op>`, and `operationPath` JSON pointers) points at an operation that exists in an `openapi`-typed source; references into a local AsyncAPI 3.x source (`operationId`, `operationPath`, `channelPath`) are checked against its root `operations` and `channels`, with a warning when the step `action` differs from the operation's. Offline by default; plain HTTP is always refused.

```text
$ arazzo-maestro lint examples/shop.arazzo.yaml
OK: examples/shop.arazzo.yaml, no issues found

$ arazzo-maestro lint broken.yaml
[error] arazzo: value does not match expected pattern '^1\\.0\\.\\d+(-.+)?$'
[error] workflows[happy-path-checkout].steps[list-catalog].operationId: operation "createOrder" not found in source "shop-api"
Error: 2 issue(s) found
```

### 🎨 Themes

Five themes ship built-in: `maestro` (default) and `maestro-linen`, matched to the project's landing page, plus the neutral `light` and `dark`, and `pb33f`. All pass WCAG 2.2 AA on all critical colour pairs, verified in tests.

Customise without rebuilding by dropping a `themes.yml` at the root of your project:

```yaml
# themes.yml, change the default with one line
default: dark
```

Or override / extend:

```yaml
default: corporate

themes:
  - name: corporate
    font: serif      # sans | serif | mono (system stacks only)
    shape: square    # rounded | square
    colors:
      bg: "#fafaf7"
      cardBg: "#ffffff"
      runtime: "#7e22ce"
      # …
```

Custom themes that drop below WCAG AA contrast emit warnings at load time. See [`themes.yml.example`](./themes.yml.example) for the full template, and [`internal/theme/themes/builtin.yml`](./internal/theme/themes/builtin.yml) for the reference palette.

### 📋 Arazzo coverage

What works, what degrades, and what is missing, audited field by field
against the official Arazzo 1.1.0 spec: the full, honest matrix lives
in [`docs/SPEC_COMPLIANCE.md`](./docs/SPEC_COMPLIANCE.md).
The short version:

- **Solid**: the core path: `info`/`sourceDescriptions`/`workflows`,
  steps with `operationId` (short + qualified) or `operationPath`,
  parameters (path/query/header/cookie/querystring), request bodies with whole-string and
  embedded `{$expr}` substitution and payload replacements, success
  criteria conditions, outputs and capture chaining,
  `onSuccess`/`onFailure` rendered, followed by the generators on the
  success path (`goto`/`end`), self-retries turned into polling. Nested
  `step.workflowId` steps render with a workflow tag and link; the
  generators skip them with an explicit not-supported comment.
- **Validated but dropped downstream**: reusable `components.inputs`
  schemas and, inside `inputs`, arrays/enums/`$ref`: the official
  JSON Schema pass accepts them, the renderer and generators do not
  act on them yet (only `view --format mcp` writes them, inlined). `components` and their `$components.*` references
  are inlined at parse time, workflow-level parameters/actions are
  merged into every step (overridable per step), `dependsOn` targets
  are validated and rendered, `Criterion.type`/`context` and input
  `required`/nested properties are carried through.
- **Known non-compliances** (each tracked): dotted names and
  `$inputs` pointer sub-access cannot be rendered by Hurl (templating
  limitations, flagged in the generated file); `#/json-pointer`
  sub-access on `$steps` outputs IS translated in both generators
  (derived captures in Hurl, value navigation in k6), and `$inputs`
  sub-access is translated in k6. Each document is linted against the
  official schema of its version (1.0 or 1.1, both embedded), the 1.1
  one with a few documented load-time overrides (see
  [`SPEC_COMPLIANCE.md`](./docs/SPEC_COMPLIANCE.md#embedded-11-schema-overrides)). AsyncAPI steps are
  linted against their local AsyncAPI 3.x document and rendered, but no
  message is generated.

### 🧪 Test generation

Turn an Arazzo workflow into a runnable test artifact, then run it against any environment. The subcommand grammar names the kind of test first, the target technology second:

```text
arazzo-maestro test gen e2e  <file> [flags]      End-to-end functional tests (Hurl)
arazzo-maestro test run e2e  <file> [flags]      Generate + run them against an endpoint
arazzo-maestro test gen perf <file> [flags]      Load / performance tests (k6)
```

- **`e2e --format=hurl`** (default): one `.hurl` per workflow, every request prefixed with the `{{baseUrl}}` variable (one per OpenAPI source when a workflow calls several APIs) so the same file runs against staging, pre-prod or a local mock. `test run e2e` generates and executes them with [Hurl](https://hurl.dev), with an optional HTML report.
- **`perf --format=k6`**: one k6 script per workflow; load profile and thresholds from `--vus` / `--duration` / `--threshold`, target from the `BASE_URL` env var (`BASE_URL_<source>` when a workflow calls several OpenAPI sources).

Both commands lint the document first and refuse one with errors. Parameters, outputs (response headers included), success criteria (`&&`, `regex` and `jsonpath` conditions become Hurl asserts and k6 checks, and a failed check fails the k6 run) and runtime expressions (including the embedded `{$expr}` form) are translated per format; a step that retries itself polls, a branching workflow follows its success path, and credentials declared by OpenAPI `securitySchemes` are sent from run-time variables. Unresolvable parts degrade to comments rather than guesses, and secrets stay out of the YAML (run-time inputs, captured outputs, self-provisioned data).

📖 Full guide, the Arazzo→Hurl translation table and the test-data model: [`TEST_GENERATION`](./docs/TEST_GENERATION.md).

### 🌱 Eco-design and accessibility

These are **engineering constraints**, not afterthoughts. The rules are formalised in [`.agents/rules/`](./.agents/rules/) and enforced by reviews and tests:

- **Eco-design**: 0 network requests at page load and no JavaScript (the Tailwind CSS the page uses is embedded), ~36 kB HTML, ~6 kB gzipped, no fonts loaded from third parties, single Go binary (~20 MB) packaged in a `FROM scratch` Docker image.
- **Accessibility**: WCAG 2.2 AA contrasts (4.5:1 on body text), semantic HTML (`<main>`, `<section>`, `<h1>`→`<h2>`→`<h3>`), `aria-hidden` on decorative icons, visible focus, `prefers-reduced-motion` honoured, no info conveyed by colour alone, fluid `rem` sizing.

### 🧰 Built-in CLI

```text
arazzo-maestro --version                         Print version and exit
arazzo-maestro lint <file>...                    Validate against schema + rules + cross-file
arazzo-maestro view <file> [flags]               Render to HTML, Mermaid, Markdown or MCP tools
arazzo-maestro test gen e2e  <file> [flags]      Generate e2e tests (hurl)
arazzo-maestro test run e2e  <file> [flags]      Generate + run e2e tests, optional HTML report
arazzo-maestro test gen perf <file> [flags]      Generate perf tests (k6)

view flags:
  -o, --output <dir>          Output directory (default: dist)
      --workflow <id>         Only render this workflow
      --no-index              Skip generating index.html (llms.txt for markdown)
      --theme <name>          Theme (default: maestro, or themes.yml's default:)
      --themes <path>         Path to a themes YAML (bypasses ./themes.yml)
      --list-themes           List available themes and exit
      --layout <orientation>  Diagram orientation: portrait (default) or landscape
      --format <name>         Output format: html (default), mermaid (one .mmd per workflow), markdown (one .md per workflow, plus llms.txt) or mcp (one .mcp-tools.json per document)

test gen e2e flags:
  -o, --output <dir>          Output directory (default: dist)
      --workflow <id>         Only generate this workflow
      --format <name>         Output format (default: hurl)

test run e2e flags:
      --base-url <url>        Target endpoint, e.g. https://staging.example.com/api/v1 (required);
                              repeat as <source>=<url> for one host per OpenAPI source
      --report-html <dir>     Also write a Hurl HTML report to this directory
      --variable <name=value> Hurl variable for a workflow input (repeatable)
      --workflow <id>         Only run this workflow
      --format <name>         Output format (default: hurl)

test gen perf flags:
  -o, --output <dir>          Output directory (default: dist)
      --workflow <id>         Only generate this workflow
      --format <name>         Output format (default: k6)
      --vus <n>               Concurrent virtual users (default: 1)
      --duration <d>          Test duration (e.g. 30s, 5m) (default: 30s)
      --threshold <m=expr>    k6 threshold as metric=expression (repeatable)

remote source flags (lint and every test command):
      --allow-remote          Fetch HTTPS sourceDescriptions URLs (plain HTTP is always refused)
      --remote-max-size <n>   Maximum size of a fetched source, bytes or KiB/MiB suffix (default: 2MiB)
      --remote-timeout <d>    Timeout for fetching one source (default: 5s)
      --remote-max-redirects <n>  Redirects followed when fetching a source (default: 2)
```

## Architecture

```
internal/
├── model/         Pure data types + small shared helpers on them
├── parser/        YAML → model.ArazzoDocument
├── expr/          Runtime-expression parsing shared by both generators
├── oasresolver/   Loads an OpenAPI 3.x doc (via pb33f/libopenapi), local or
│                  HTTPS behind --allow-remote, and resolves
│                  operationIds → (Method, Path, BaseURL, Spec)
├── linter/        Validates a document, three passes:
│                  schema.go (official JSON Schema, via santhosh-tekuri/jsonschema)
│                  linter.go (uniqueness, $steps.X.outputs.Y references)
│                  crossfile.go (sourceDescriptions[].url → oasresolver, opId checks)
│                  asyncapi.go (local AsyncAPI 3.x operations and channels)
├── payload/       Applies requestBody replacements (RFC 6901 targets)
├── hurlgen/       model.Workflow + oasresolver → Hurl (.hurl) e2e test text
├── k6gen/         model.Workflow + oasresolver → k6 (.k6.js) perf test script
├── theme/         Loads built-in + user themes, validates, audits WCAG contrast
├── renderer/      model + theme → standalone HTML (html/template + embedded assets)
├── mermaidgen/    model.Workflow → Mermaid flowchart (.mmd) text (no theme, no external library)
├── mdgen/         model.Workflow + oasresolver → agent-facing Markdown (.md) + llms.txt index
└── mcpgen/        model → MCP tool definitions (.mcp-tools.json, a tools/list result)
cmd/arazzo-maestro/   Cobra CLI entry point
```

Dependency graph: `model` → ∅, `expr` → ∅, `parser` → `model`, `oasresolver` → `model` + `expr` (external: `pb33f/libopenapi`), `payload` → `model` + `expr`, `linter` → `parser` + `model` + `oasresolver`, `hurlgen`/`k6gen` → `model` + `expr` + `payload` + `oasresolver`, `theme` → ∅, `renderer` → `model` + `oasresolver` + `theme`, `mermaidgen` / `mdgen` → `model` + `oasresolver`, `mcpgen` → `model`, `cmd` → all. No cycles.

## What makes us different

There are already Arazzo plugins for VS Code and a Node-based validator from Jentic. They solve **authoring**: autocomplete, in-IDE preview, live validation while typing. We solve everything that happens **after** authoring:

| | Editor plugins | `arazzo-maestro` |
|---|---|---|
| Validate in CI / GitHub Actions / pre-commit | ❌ | ✅ |
| Share rendering with non-devs | ❌ Needs the IDE | ✅ Standalone HTML, any browser |
| Versionable artifact (commit, deploy to Pages) | ❌ Nothing to commit | ✅ HTML pages or Mermaid `.mmd` (renders on GitHub) |
| Zero runtime dependency | ❌ Needs IDE | ✅ Single Go binary, `FROM scratch` Docker |
| Cross-editor (vim, emacs, Zed, Cursor…) | ❌ Lock-in | ✅ Any editor or none |
| Explicit eco-design + accessibility contract | ❌ | ✅ Enforced by rules + tests |

These are complementary. The same user can have a VS Code plugin **and** `arazzo-maestro` in their CI.

## Examples

Ready-to-copy recipes for **CI** (GitHub Actions + Pages), a **pre-commit hook**, and **Docker** (`FROM scratch`, ~20 MB) live in [`RECIPES`](./docs/RECIPES.md).

## Roadmap

Core (parse, lint, render, themes, e2e + perf test generation, landscape, Mermaid, Markdown and MCP `view` outputs) is shipped, as are opt-in HTTPS sources (`--allow-remote`) and the spec-compliance wave (components, workflow-level defaults and `dependsOn`, `operationPath`, criterion `context`/`type`, JSON-pointer sub-access). What's next: the OpenSSF `passing` badge, binary-size shrink, nested workflow execution, PNG/WebP export. Full checklist of done and planned items in [`docs/ROADMAP.md`](./docs/ROADMAP.md).

## Documentation

Published at [arazzo-maestro.dev/docs](https://arazzo-maestro.dev/docs/).

- [`GETTING_STARTED.md`](./docs/GETTING_STARTED.md), why use it, install, a first tour of `lint`, `view` and `test`
- [`CLI.md`](./docs/CLI.md), every command and flag
- [`TEST_GENERATION.md`](./docs/TEST_GENERATION.md), the full e2e (Hurl) + perf (k6) generation guide, translation tables and test-data model
- [`RECIPES.md`](./docs/RECIPES.md), CI, pre-commit and Docker integrations
- [`ROADMAP.md`](./docs/ROADMAP.md), shipped milestones and what's planned next
- [`SPEC_COMPLIANCE.md`](./docs/SPEC_COMPLIANCE.md), field-by-field status against the official Arazzo spec, audited
- [`AGENTS.md`](./AGENTS.md), entry point for any coding agent (humans too) working on this repo
- [`CONTRIBUTING.md`](./CONTRIBUTING.md), dev environment + PR checklist + conventions
- [`SECURITY.md`](./SECURITY.md), vulnerability reporting policy (private GitHub Security Advisories)
- [`.agents/rules/`](./.agents/rules/), eco-design, accessibility, code-style, testing, generated-code and spec-fidelity rules
- [`themes.yml.example`](./themes.yml.example), annotated theme template
- [`examples/`](./examples/), `*.arazzo.yaml` (Arazzo files, picked up by `make dist` / `make lint`) + their referenced OpenAPI contracts
- [`Makefile`](./Makefile), the canonical `make help|build|test|vet|lint|dist|hurl|perf|agents|css|site|landing-sync|landing-check|clean` targets
- [`Dockerfile`](./Dockerfile), multi-stage `FROM scratch` build, accepts `--build-arg VERSION=…`

## Metrics

| Metric | Value |
|---|---|
| Generated HTML (`happy-path-checkout.html`) | ~36 kB raw, ~6 kB gzipped, CSS included |
| Network requests at page load | 0 |
| Binary size (`-s -w -trimpath`) | ~20 MB |
| Docker image (`FROM scratch`) | ~20 MB |
| Direct dependencies | 4 (`cobra`, `yaml.v3`, `jsonschema`, `libopenapi`) |
| Lines of Go (excl. tests) | ~10,400 |
| Test coverage | parser 91 %, linter 92 %, oasresolver 93 %, hurlgen 97 %, k6gen 98 %, expr 99 %, payload 92 %, mermaidgen 96 %, mdgen 84 %, mcpgen 93 %, theme 87 %, renderer 84 %, model 90 %, cmd 88 % |
| Built-in themes WCAG AA conformance | 100 % of the pairs `theme.Audit()` checks (text 4.5:1, borders 3:1) |

## Feedback

Found a bug, or have an idea to improve the tool? Your feedback is welcome:

- **Bug reports and feature requests**: [open an issue](https://github.com/emmanuelperu/arazzo-maestro/issues). Please describe what you expected, what happened, and the `arazzo-maestro` version where relevant.
- **Security vulnerabilities**: do not open a public issue. Follow the private disclosure process in [`SECURITY.md`](./SECURITY.md).

## Contributing

PRs welcome. See [`CONTRIBUTING.md`](./CONTRIBUTING.md) for the full
guide (dev environment, PR checklist, conventions). The short version:

1. Read [`AGENTS.md`](./AGENTS.md) and the rules in [`.agents/rules/`](./.agents/rules/).
2. `make test vet`: both must be clean.
3. `make lint`: every `examples/*.arazzo.yaml` must lint with no issues.
4. `make dist`: every example must render without errors.
5. If you touch the HTML output, attach the gzipped byte count of an `examples/*.arazzo.yaml` rendering to the PR. Regressions > 10 % require discussion.

## Security

Please **do not** open public issues for security reports. See
[`SECURITY.md`](./SECURITY.md) for the supported channels and our
coordinated disclosure timeline.

## License

[Apache 2.0](./LICENSE). Compatible with enterprise legal review; patent grant included.

## Acknowledgements

- The [OpenAPI Initiative](https://www.openapis.org/) for the Arazzo specification.
- [`santhosh-tekuri/jsonschema`](https://github.com/santhosh-tekuri/jsonschema), the JSON Schema validator powering the linter's first pass.
- [`pb33f/libopenapi`](https://github.com/pb33f/libopenapi), the OpenAPI 3.x parser behind `oasresolver`.
- [Hurl](https://hurl.dev) and [k6](https://k6.io), the runners targeted by the test generators.
- [Cobra](https://github.com/spf13/cobra), CLI framework.
- [`yaml.v3`](https://gopkg.in/yaml.v3), YAML parsing with node-level access.
- The [WebAIM](https://webaim.org/) contrast checker, the reference we test against.
