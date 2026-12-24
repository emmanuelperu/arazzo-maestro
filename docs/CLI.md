# CLI reference

Every `arazzo-maestro` command with its flags, defaults and exit status.

| Command | What it does |
|---|---|
| `arazzo-maestro lint <file>...` | Check schema, semantic rules, and OpenAPI and AsyncAPI operations |
| `arazzo-maestro view <file> [flags]` | Render each workflow to HTML, Mermaid, Markdown or MCP tool definitions |
| `arazzo-maestro test gen e2e <file> [flags]` | Generate end-to-end tests (Hurl) |
| `arazzo-maestro test run e2e <file> [flags]` | Generate and run them against an endpoint |
| `arazzo-maestro test gen perf <file> [flags]` | Generate load tests (k6) |
| `arazzo-maestro --version` | Print the version |
| `arazzo-maestro completion <shell>` | Shell completion script (bash, zsh, fish, powershell) |

Every command prints its full help with `--help`.

Every command rejects a document nested deeper than 128 levels (aliases expanded; the error names the line), whose aliases repeat more than 8 MiB of text, or whose workflow-level parameters would be copied into steps more than 100,000 times in total. Ctrl-C (SIGINT) stops any command with exit status 130 (SIGTERM: 143): `test run e2e` stops `hurl` and removes its temporary directory first, and a command still busy after one second, or a second signal, exits at once.

## lint

```bash
arazzo-maestro lint <file>... [flags]
```

Runs three passes on each file:

1. **JSON Schema**: the official Arazzo schema (1.0 or 1.1, picked by the document's `arazzo` version): types, required fields, enums, patterns.
2. **Semantic rules**: unique `workflowId` and `stepId` (a control character in one is an error, any other id outside the spec's recommended `[A-Za-z0-9_-]+` a warning), `$steps.<id>.outputs.<name>` references that resolve, no reference to a later step, no duplicate parameter in a step, workflow or action list (same `name` and `in`, header names case-insensitive), action parameters without `in`, a warning for a `$inputs.<name>` the workflow `inputs` do not declare, and a warning for an `operationId` step on an `asyncapi` source without `action` (`operationPath` steps are exempt: the published 1.1 schema refuses `action` there, [OAI#657](https://github.com/OAI/Arazzo-Specification/issues/657)).
3. **Cross-file**: loads every OpenAPI document listed under `sourceDescriptions` and checks that each `operationId` (short or `$sourceDescriptions.<name>.<op>`) and `operationPath` points at an operation that exists. Local AsyncAPI 3.x sources are read too: their `operationId`, `operationPath` (`#/operations/<id>`) and `channelPath` references must exist, and a step `action` that differs from the operation's is a warning (a possible client/server perspective difference, [OAI#692](https://github.com/OAI/Arazzo-Specification/issues/692)); an AsyncAPI 2.x document or an HTTPS AsyncAPI source keeps a "not checked" warning.

Output is one finding per line, prefixed `[error]` or `[warning]`; details such as a source's load errors follow on tab-indented continuation lines, and control characters from the document are printed escaped. With several files, each line is prefixed with its file, so a pre-commit hook can pass every staged file at once.

**Exit status**: 1 as soon as one file has an error; warnings alone exit 0.

| Flag | Default | Meaning |
|---|---|---|
| `--allow-remote` | off | Fetch HTTPS `sourceDescriptions` URLs (plain HTTP is always refused) |
| `--remote-max-size` | `2MiB` | Maximum size of a fetched source, in bytes or with a KiB/MiB suffix |
| `--remote-timeout` | `5s` | Timeout for fetching one source |
| `--remote-max-redirects` | `2` | Redirects followed when fetching a source (0 follows none) |

The remote flags are the same on every `test` command.

## view

```bash
arazzo-maestro view <file> [flags]
```

Writes one page per workflow plus an `index.html` linking them. HTML pages are standalone: no network request, no JavaScript, system fonts only. To show each step's HTTP method and path, `view` loads the local OpenAPI files named in `sourceDescriptions`; it never fetches remote URLs (it has no `--allow-remote`), and a source that does not load only drops those lines, with a warning. Control characters in the source warnings, `wrote` lines, workflow ids and theme names `view` prints are escaped as in `lint`, and a `workflowId` holding one is refused as a file name (`--format mcp`, which names its file after the document, only warns). With `--format mermaid`, writes one `.mmd` flowchart per workflow instead. With `--format markdown`, writes one `<workflowId>.md` per workflow for AI agents and readers of plain text: inputs, steps in order with the HTTP method, path and source of each operation (or its raw reference when the source does not load), parameters, request body, success criteria, `onSuccess` / `onFailure` (stating the spec default when omitted) and outputs. Summaries and descriptions are written as escaped plain text, so the author's Markdown shows literally. It also writes an `llms.txt` index next to them, following the [llms.txt](https://llmstxt.org/) convention: the `info` title as heading, the `info` summary (or else the description) as a quote, then one link per workflow to its `.md` file with the workflow summary; `--no-index` or `--workflow` skips it. With `--format mcp`, writes one `<doc>.mcp-tools.json` per document (`<doc>` is named as by `test gen`: the file name without `.arazzo.yaml` or `.arazzo.yml`, or else without its extension), shaped like the result of an [MCP](https://modelcontextprotocol.io/specification/2026-07-28/server/tools) `tools/list` call: one tool per workflow, in document order, with the `workflowId` as `name`, the `summary` as `title`, the `description` followed by the output names as `description`, and the `inputs` JSON Schema as authored as `inputSchema` (`{"type": "object", "additionalProperties": false}` when the workflow has no inputs). `$ref: '#/components/inputs/<name>'` references are inlined, up to 10,000 schema nodes per document, shared by all its workflows; any other `$ref`, and any past that cap, is kept with a warning naming each affected workflow. A `$ref` under `default`, `const`, `enum` or `examples` is a value, not a schema, and stays as written. No `outputSchema` is written: outputs are runtime expressions with no declared type. A `workflowId` outside the MCP tool name recommendation (1 to 128 characters among `A-Z`, `a-z`, `0-9`, `_`, `-` and `.`) or used twice gets a warning, and the tool is still written. These are static definitions: arazzo-maestro does not run an MCP server. `--theme`, `--themes` and `--layout` are ignored with a warning by the three non-HTML formats, and `--no-index` by `--format mermaid` and `--format mcp`, which write no index. A workflow page (HTML, Mermaid or Markdown) over 64 MiB is an error and is not written.

| Flag | Default | Meaning |
|---|---|---|
| `-o`, `--output` | `dist` | Output directory |
| `--workflow` | all | Only render this workflow (no `index.html` or `llms.txt` then) |
| `--no-index` | off | Skip `index.html` (`llms.txt` with `--format markdown`) |
| `--format` | `html` | `html`, `mermaid`, `markdown` or `mcp` |
| `--layout` | `portrait` | Diagram orientation: `portrait` or `landscape` |
| `--theme` | `maestro` | Theme name, or the `default:` of `./themes.yml` |
| `--themes` | | Path to a themes file (bypasses `./themes.yml` discovery) |
| `--list-themes` | | List available themes and exit |

### Themes

Five themes are built in: `maestro` (default) and `maestro-linen`, matched to the project's landing page, plus the neutral `light` and `dark`, and `pb33f`. All pass WCAG 2.2 AA contrast.

To change the default for a project, drop a `themes.yml` next to where you run the command:

```yaml
default: dark
```

The same file can define your own themes (colours, `sans` / `serif` / `mono` font, rounded or square shapes). A custom theme that falls below WCAG AA contrast prints a warning at load time. The annotated template is [`themes.yml.example`](../themes.yml.example).

## test gen e2e

```bash
arazzo-maestro test gen e2e <file> [flags]
```

Writes one Hurl file per workflow under `<output>/e2e/hurl/<arazzo-name>/<workflowId>.hurl`. Every request is prefixed with the `{{baseUrl}}` variable (`{{baseUrl_<source>}}` per source when the workflow calls several OpenAPI sources), so the same file runs against any environment.

**Lint first**: every test command runs the three passes of [`lint`](#lint) on the whole document before generating, with the same remote source flags. Findings go to stderr. Warnings do not block. An error anywhere in the document, even in a workflow left out by `--workflow`, writes no file and exits 1. A document with no finding prints nothing on stderr.

| Flag | Default | Meaning |
|---|---|---|
| `-o`, `--output` | `dist` | Output directory |
| `--workflow` | all | Only generate this workflow |
| `--format` | `hurl` | Output format (only `hurl` today) |

## test run e2e

```bash
arazzo-maestro test run e2e <file> --base-url <url> [flags]
```

Lints the document first, like [`test gen e2e`](#test-gen-e2e): a lint error exits 1 before any test is generated or `hurl` is started. Then generates the Hurl tests to a temporary directory and runs them with `hurl`, which must be on your `PATH` ([required version](TEST_GENERATION.md#tool-versions)). The exit status mirrors Hurl: non-zero when any test fails.

| Flag | Default | Meaning |
|---|---|---|
| `--base-url` | required | Target endpoint. Repeat as `<source>=<url>` to give each OpenAPI source its own host |
| `--variable` | | Value for a workflow input, as `name=value` (repeatable) |
| `--report-html` | | Also write Hurl's HTML report to this directory, even on failure |
| `--workflow` | all | Only run this workflow |
| `--format` | `hurl` | Test format (only `hurl` today) |

The header of each generated file lists the inputs the workflow expects, including the credential of any OpenAPI `securitySchemes` entry the operations require (an input named after the scheme, e.g. `--variable bearerAuth=<token>`, prefixed with the source name when two sources share a scheme name, e.g. `hotels_bearerAuth`). A workflow that calls two APIs takes one base URL per source:

```bash
arazzo-maestro test run e2e examples/travel.arazzo.yaml \
  --base-url flights=https://flights.staging.example.com \
  --base-url hotels=https://hotels.staging.example.com \
  --variable flightNumber=AF1234 --variable traveller='Ada Lovelace' \
  --variable nights=3
```

## test gen perf

```bash
arazzo-maestro test gen perf <file> [flags]
```

Lints the document first, like [`test gen e2e`](#test-gen-e2e): a lint error writes no file and exits 1, warnings do not block. Writes one k6 script per workflow under `<output>/perf/k6/<arazzo-name>/<workflowId>.k6.js`. Arazzo says nothing about load, so the profile comes from flags and is written into the script's `options`. The script reads its target from the `BASE_URL` environment variable (`BASE_URL_<source>` per source when the workflow calls several OpenAPI sources; default: the OpenAPI `servers` URL) and each workflow input from a variable of the same name, credentials included (`-e bearerAuth=<token>`). A credential left unset is sent empty, not refused:

```bash
k6 run -e BASE_URL=https://staging.example.com -e productId=p-001 out.k6.js
```

| Flag | Default | Meaning |
|---|---|---|
| `-o`, `--output` | `dist` | Output directory |
| `--workflow` | all | Only generate this workflow |
| `--format` | `k6` | Output format (only `k6` today) |
| `--vus` | `1` | Concurrent virtual users |
| `--duration` | `30s` | Test duration (e.g. `30s`, `5m`) |
| `--threshold` | | k6 threshold as `metric=expression` (repeatable); a bare expression applies to `http_req_duration`; without a `checks` threshold, `checks=rate==1` is set |

The `test` commands only test HTTP steps: AsyncAPI steps are left out, with a warning on stderr.

How each Arazzo construct is translated, and where test data comes from: [Test generation](TEST_GENERATION.md).
