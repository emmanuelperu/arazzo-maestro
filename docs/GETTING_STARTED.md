# Getting started

`arazzo-maestro` is a single Go binary that takes an [Arazzo](https://spec.openapis.org/arazzo/latest.html) workflow file and the OpenAPI contracts it references, and gives you three things:

- **`lint`**: is the workflow valid, and does every step point at an operation that really exists?
- **`view`**: a standalone HTML page (or a Mermaid flowchart, or agent-facing Markdown with an `llms.txt` index) per workflow, or MCP tool definitions per document, to share with people who will never open the YAML.
- **`test`**: runnable end-to-end tests ([Hurl](https://hurl.dev)) and load tests ([k6](https://k6.io)) generated from the workflow.

## Why use it

An Arazzo file describes a sequence of API calls: log in, create an order, pay, check the status. Written by hand, it drifts: an `operationId` gets renamed in the OpenAPI contract, a step references the output of a step that no longer exists, and nothing tells you until someone reads it closely.

| You want to | `arazzo-maestro` gives you |
|---|---|
| Catch broken workflows in CI | `lint`: deterministic, offline, exit code 1 on any error, one finding per line |
| Show a workflow to product, QA or support | `view`: one HTML page per workflow, no server, no login, works offline |
| Check the workflow against a real environment | `test run e2e`: generates Hurl tests and runs them against the URL you pass |
| Load-test the same journey | `test gen perf`: a k6 script per workflow, load profile from flags |

What it is not: an IDE plugin, a live editor, a full OpenAPI validator, or a workflow runtime. It reads your files and produces artifacts; your existing tools run them.

## Install

Pick one; it is the same binary.

**With Go** (1.26 or newer):

```bash
go install github.com/emmanuelperu/arazzo-maestro/cmd/arazzo-maestro@latest
```

**With Docker** (multi-arch image, amd64 and arm64):

```bash
docker run --rm -v "$PWD":/work -w /work \
  ghcr.io/emmanuelperu/arazzo-maestro:latest \
  lint workflow.arazzo.yaml
```

The image runs `lint`, `view` and `test gen`. `test run e2e` needs the `hurl` binary, which the image does not ship. More options in the [Docker recipe](RECIPES.md#docker).

**Prebuilt binary**: Linux and macOS on amd64 and arm64, Windows on amd64, from the [releases page](https://github.com/emmanuelperu/arazzo-maestro/releases). Each archive comes with a cosign signature, an SBOM and a SHA-256 checksum.

Check the install:

```bash
arazzo-maestro --version
```

## A first tour

The repository ships complete examples under [`examples/`](../examples/): an Arazzo file next to the OpenAPI contract it references. The commands below use `examples/shop.arazzo.yaml`.

### 1. Lint

```bash
arazzo-maestro lint examples/shop.arazzo.yaml
```

```text
OK: examples/shop.arazzo.yaml, no issues found
```

When something is wrong, each finding names the workflow, the step and the field. Here a step id is duplicated and an `operationId` has a typo:

```text
[error] workflows[happy-path-checkout].steps: duplicate stepId "list-catalog" (2 occurrences)
[error] workflows[happy-path-checkout].steps[list-catalog].operationId: operation "listProduct" not found in source "shop-api"
Error: 2 issue(s) found
```

The exit status is 1, so CI stops there.

### 2. View

```bash
arazzo-maestro view examples/shop.arazzo.yaml
```

```text
wrote dist/happy-path-checkout.html
wrote dist/payment-refused-path.html
wrote dist/index.html
```

Open `dist/index.html` in a browser. Each page is self-contained (no network request, no JavaScript), so you can commit it, attach it to a ticket or publish it on GitHub Pages.

### 3. Test

Generate the end-to-end tests:

```bash
arazzo-maestro test gen e2e examples/shop.arazzo.yaml
```

```text
wrote dist/e2e/hurl/shop/happy-path-checkout.hurl
wrote dist/e2e/hurl/shop/payment-refused-path.hurl
```

Or generate and run them in one go against an environment (needs `hurl` on your `PATH`, see the [required version](TEST_GENERATION.md#tool-versions)). The workflow inputs, listed in the header of each generated file, are passed with `--variable`:

```bash
arazzo-maestro test run e2e examples/shop.arazzo.yaml \
  --base-url https://staging.example.com/api/v1 \
  --variable productId=p-001 --variable orderId=ord-1 \
  --variable acceptLanguage=en \
  --report-html dist/hurl-report
```

When the OpenAPI contract declares `securitySchemes`, the credential is one more input named after the scheme (for example `--variable bearerAuth=<token>`, prefixed with the source name when two sources share a scheme name); see [Test generation](TEST_GENERATION.md).

Only HTTP steps are tested. AsyncAPI steps are linted and rendered, not tested.

## Next steps

- [CLI reference](CLI.md): every command and flag.
- [Test generation](TEST_GENERATION.md): how a workflow becomes Hurl and k6 tests, and where test data comes from.
- [Recipes](RECIPES.md): GitHub Actions, pre-commit hook, Docker.
- [Spec compliance](SPEC_COMPLIANCE.md): what is supported, field by field.
