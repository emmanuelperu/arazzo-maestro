# Test generation

Turn an Arazzo workflow into a runnable test artifact, then run it against any environment. The subcommand grammar reflects what kind of test you want, and only then the target technology:

```text
arazzo-maestro test gen e2e  <file> [flags]      Write end-to-end functional tests to disk
arazzo-maestro test run e2e  <file> [flags]      Generate + run them against an endpoint
arazzo-maestro test gen perf <file> [flags]      Load / performance tests (k6)
```

The kind (`e2e` / `perf`) is a subcommand so each one declares its own flags: e2e doesn't pretend to know about virtual users, perf doesn't pretend to know about response assertions. The target technology is picked through `--format`, with a sensible default per kind. Each command checks the combination before generating anything, so `--format=drill` on `e2e` is rejected with `unsupported format`.

## Tool versions

The generated files require **Hurl 8.1.0** and **k6 2.4.0**, or later. Every file states it in its header, and CI uses exactly these versions to run tests generated from small sample workflows and to parse every file under `examples/generated/`. Older versions may work but are not tested, and nothing checks the installed version at run time.

> **Only HTTP steps are tested.** AsyncAPI message steps are linted and rendered, but no message is sent or received: the generated file holds a `not supported:` comment instead, and the command prints how many steps it left out. A passing run says nothing about those steps.

## Lint before generating

Generating tests requires a document that passes `lint`. Each of the three commands first runs the same three passes as `arazzo-maestro lint` (JSON Schema, semantic rules, cross-file checks against the OpenAPI sources) on the whole document, reading remote sources with the same `--allow-remote` flags as generation. Findings are printed to stderr, one finding per line, in the `lint` format:

- **warnings** do not block: the tests are generated (and run, for `test run e2e`) as usual;
- **an error**, anywhere in the document, refuses generation: no file is written, `hurl` is not started, and the command exits 1. `--workflow` does not narrow the check: an error in another workflow still refuses.

There is no flag to skip this check. A document with no finding prints nothing on stderr, apart from the warning about untested AsyncAPI steps.

## e2e: `--format=hurl` (default)

Each workflow produces one `.hurl` file under the output directory, organised by kind / format / Arazzo source:

```bash
arazzo-maestro test gen e2e examples/shop.arazzo.yaml -o dist/
# → wrote dist/e2e/hurl/shop/happy-path-checkout.hurl
# → wrote dist/e2e/hurl/shop/payment-refused-path.hurl
```

The `e2e/<format>/<arazzo-name>/` prefix is added by the CLI so a single output directory can hold artifacts for several Arazzo files and several kinds (e2e, perf, ...) without collisions, and so the on-disk layout mirrors the subcommand grammar.

The generator delegates `operationId` and `operationPath` resolution to the OpenAPI sources declared under `sourceDescriptions` (local files, or HTTPS URLs with `--allow-remote`: see [Remote OpenAPI sources](#remote-openapi-sources)). Resolved steps emit real `METHOD {{baseUrl}}/path` request lines with path parameters substituted; an operation that does not resolve is a lint error, so the document is refused before any file is written (see [Lint before generating](#lint-before-generating)). Steps that invoke another workflow (`workflowId`) and AsyncAPI message steps (`channelPath`, `action: send|receive`, or an `operationId` / `operationPath` on a `type: asyncapi` source) emit an explicit not-supported comment and no request at all, and references to their outputs stay visibly untranslated (no capture would ever define them).

The request host is never hard-coded. Every request line is prefixed with the `{{baseUrl}}` Hurl variable, so the **same** `.hurl` file runs unchanged against staging, pre-production or a local mock by passing the endpoint at run time. The OpenAPI `servers:` URL, when present, is surfaced in the file header as the documented default.

A workflow whose requests target several OpenAPI sources gets one variable per source instead, named after its `sourceDescriptions` entry: `{{baseUrl_flights}}`, `{{baseUrl_hotels}}` (k6: `BASE_URL_flights`, `BASE_URL_hotels`), so each API can run on its own host. A single-source workflow keeps `{{baseUrl}}` and `BASE_URL`. [`travel.arazzo.yaml`](../examples/travel.arazzo.yaml) books a flight and a hotel on two hosts.

Arazzo step features translated:

| Arazzo                     | Hurl                                          |
|----------------------------|-----------------------------------------------|
| request host               | `{{baseUrl}}` variable (set per environment)  |
| `parameters` in=header     | header lines on the request; an entry with an empty name (header, query, cookie or form field) is left out with a `not sent:` comment, Hurl keys cannot be empty; so is a header (parameter, apiKey credential or `Content-Type`) whose name is not an RFC 9110 token or whose value holds CR, LF or NUL, in both generators. In every location (header, query, cookie and form field, and the path for JSON text), non-string values are sent as JSON text and edge spaces are kept (`\u{20}`) |
| `parameters` in=query      | `[QueryStringParams]` block                   |
| `parameters` in=path       | substituted into the URL template; a space, `#`, `?` or control character in the OpenAPI path key itself is percent-encoded, in both generators |
| `parameters` in=cookie     | `[Cookies]` block                             |
| `parameters` in=querystring | appended to the request URL; control characters are percent-encoded (`%0A`), in both generators |
| `step.outputs`             | `[Captures]` with `jsonpath` / `status` / `header`; a 1.1 Selector Object on `$response.body` too (`jsonpointer`, or RFC 9535 `jsonpath` as written) |
| `step.successCriteria`     | status line + `[Asserts]` (see below)         |
| `requestBody.contentType`  | `Content-Type:` header (falls back to the operation's declared type when omitted) |
| `requestBody.payload`      | a string as is; a structured payload as JSON whatever the content type, or `[FormParams]` under `application/x-www-form-urlencoded`; a literal `{{` is escaped as `\u007b` under a JSON type, as `\u{7b}` in `[FormParams]`, elsewhere a warning comment flags it |
| `requestBody.replacements` | applied to the payload (RFC 6901 target) before substitution, echoed as comments; a payload given as JSON text is decoded first, so an injected `$inputs` value is substituted as in a structured payload; `jsonpath` / `xpath` targets (1.1 `targetSelectorType`) are flagged as not applied |
| `$inputs.foo`              | `{{foo}}` (Hurl variable); an input named after a Hurl function (`newUuid`, `newDate`, `getEnv`) becomes `{{newUuid_2}}`, as the file header lists |
| `{$inputs.foo}` embedded in text | `{{foo}}` inside the string; a literal `{{` in a parameter value is escaped (`\u{7b}` in a header, query, cookie or form value, `%7B` in the URL) so Hurl sends it as text |
| `$steps.s.outputs.o`       | `{{s_o}}` (capture-chained)                   |
| `$steps.s.outputs.o#/x/0`  | `{{s_o_x_0}}` (derived capture at step `s`, pointer folded into the source jsonpath) |
| `$response.body#/x/y`      | `jsonpath "$.x.y"`                            |
| `$statusCode`              | `status`                                      |
| `$response.header.X-Id`    | `header "X-Id"`                               |

### Success criteria

Simple conditions comparing the response with a literal become real checks, in Hurl and k6 alike:

| Arazzo condition | Hurl | k6 `check()` |
|---|---|---|
| `$statusCode == 201` (the step's only status equality) | `HTTP 201` status line | `r.status === 201` |
| other `$statusCode <op> N` | `status >= 500` | `r.status >= 500` |
| `$response.body#/status == 'OK'` | `jsonpath "$.status" matches /(?i)^OK$/` | `sameText(bodyAt(r, "status"), "OK")` |
| `$response.body#/total > 0` | `jsonpath "$.total" toFloat > 0` | `asNumber(bodyAt(r, "total")) > 0` |
| `$response.body#/paid == true`, `... != null` | `jsonpath "$.paid" == true` | `bodyAt(r, "paid") === true` |
| `$response.header.X-Id == 'a'` | `header "X-Id" matches /(?i)^a$/` | `sameText(headerOf(r, "X-Id"), "a")` |
| `$statusCode == 200 && $response.body#/page == 0` | one assert per operand | `r.status === 200 && bodyAt(r, "page") === 0` |
| `type: regex`, `context: $response.header.X-Id`, `^a\d+$` | `header "X-Id" matches /^a\d+$/` | `matchesRe(headerOf(r, "X-Id"), "^a\\d+$")` |
| `type: jsonpath`, `context: $response.body`, `$.items[?@.price > 0]` | `jsonpath "$.items[?@.price > 0]" exists` | not checked (k6 has no JSONPath evaluator) |

String comparisons are case-insensitive and numeric strings (header values included) are coerced for numeric comparisons, as the Arazzo spec requires. A `!=` check fails when the value is missing, and a whole `$response.body` compared to a string reads the raw body, so plain-text responses work. String literals use single quotes (`'OK'`, `''` escapes a quote); double quotes are tolerated. A regex applies unanchored to its context (`$statusCode`, `$response.body[#/ptr]` or `$response.header.<name>`) and fails on a null or missing value; Hurl gets each control character in it as `\x{..}`. A pattern the target engine would read differently (lookaround in Hurl, inline flags, named groups, `\p` or POSIX classes such as `[:digit:]` in k6) is left alone. A jsonpath criterion passes when its RFC 9535 query on the response body returns at least one node. Anything else (`||`, `!`, grouping, an expression on the right-hand side, embedded `{$...}` in a typed condition, a Hurl jsonpath query holding `{{` or a non-printable character, a Hurl regex that Hurl's Rust regex rejects (an unescaped `{` outside a character class that does not open a counted repetition `{n}`, `{n,}` or `{n,m}`, an unescaped `[` inside a class other than a POSIX `[:name:]`, or `\Q`), `xpath`, an exponent literal in Hurl) stays a `not checked:` comment, and a criterion is translated whole or not at all. Each generated file's header says how many criteria are checked, so a partial translation is visible.

### Retry: polling a step

An `onFailure` action of `type: retry` on the step itself (no `stepId`, or its own) repeats the request until its checks pass, the classic `202 Accepted` then poll-the-status pattern. `retryLimit` defaults to 1 per the spec and an omitted `retryAfter` means no wait.

| Arazzo | Hurl | k6 |
|---|---|---|
| `retryLimit: 5`, `retryAfter: 1` | `[Options]` with `retry: 5` and `retry-interval: 1000ms` | a loop of at most 6 attempts with `sleep(1)` between them; only the last response goes through `check()`, so the pass rate is not skewed |
| retry `criteria` (retry only while `status == 'awaiting-payment'`) | not expressible: Hurl retries on any failed assert, flagged by a `# retry approximated:` comment | the loop also stops as soon as the criteria no longer hold (`// retry approximated:` when they are not translatable) |

A retry targeting another step is not generated. A step with no checked criterion is not retried, since nothing would fail; a `not retried:` comment names the action. [`order-events.arazzo.yaml`](../examples/order-events.arazzo.yaml) polls `getOrder` while the payment is being recorded.

`$inputs.foo#/x` stays flagged as untranslated in Hurl: a variable
cannot be sub-accessed at render time (member access on a structured
value is unrenderable and placeholder filters are silently ignored,
verified against hurl 8.1.0). The k6 generator translates it through a
per-reference `asJson()` parse instead.

### Branching: the success path

A generated test runs the steps a run takes when every step succeeds. It starts at the first step and, after each step, follows the first `onSuccess` action without `criteria`: a `goto` to a `stepId` of the same workflow jumps there (forward or backward), an `end` stops the file. A step with no `onSuccess` action continues with the next step in document order, as the spec defines. The header names what this leaves out:

- every step off the path produces no request and gets a `not generated: step <id> is only reachable through onFailure/goto` line when an `onFailure` action or a `goto` targets it, `not generated: step <id> is not on the success path` otherwise;
- actions with `criteria` (or an unresolved reference) passed over before the deciding action are not evaluated, with a `warning:` line naming the step;
- a step whose `onSuccess` actions all carry `criteria` continues in document order, with a `warning:` line naming it (the criteria are not evaluated at generation time);
- a `goto` that would revisit a step stops the path, with a `warning:` line naming that step;
- a `goto` to a `workflowId` stops the path after its step, with a `warning:` line naming the target workflow (nested workflows are not generated).

`onFailure` actions other than a retry on the step itself are not executed. In [`checkout-branching.arazzo.yaml`](../examples/checkout-branching.arazzo.yaml), the tests run `pay` then `confirm-order`; `cancel-order`, reached only on a declined payment, is named as not generated.

## Running against your environment: `test run e2e`

It generates the tests on the fly and executes them with [Hurl](https://hurl.dev) against the endpoint you pass, optionally writing Hurl's HTML report. You choose the target at run time, so the same workflow validates staging, then pre-prod, then prod. No environment at hand? `./mocking/start-mock-server.sh` boots a local [Microcks](https://microcks.io) instance, imports the example contracts and prints the exact commands to run the e2e and perf suites against the mocks (see [`mocking/README.md`](../mocking/README.md)):

```bash
# Run against a pre-production endpoint
arazzo-maestro test run e2e examples/shop.arazzo.yaml \
  --base-url https://staging.shop.example.com/api/v1 \
  --variable productId=p-001 --variable orderId=ord-1 --variable acceptLanguage=en

# Same thing, plus an HTML report (Hurl's native format)
arazzo-maestro test run e2e examples/shop.arazzo.yaml \
  --base-url https://staging.shop.example.com/api/v1 \
  --report-html dist/hurl-report \
  --variable productId=p-001 --variable orderId=ord-1 --variable acceptLanguage=en
# → open dist/hurl-report/index.html
```

`--base-url` sets the `{{baseUrl}}` variable. For a workflow calling several sources, repeat it as `--base-url <source>=<url>` (`--base-url flights=https://flights.staging.example.com --base-url hotels=https://hotels.staging.example.com`); a bare URL serves every source left unnamed, for APIs behind one gateway. A missing or misspelled source stops the run before Hurl starts; `--variable name=value` (repeatable) supplies the workflow inputs listed in each generated file's header. The process exit status mirrors Hurl (non-zero on any failure), and with `--report-html` the report is written even when tests fail, so CI can publish it as an artifact. Hurl must be on `PATH` ([install](https://hurl.dev/docs/installation.html), e.g. `brew install hurl`); prefer `test gen e2e` when you only want the files.

## perf: `--format=k6`

Each workflow becomes one k6 script (issue #22):

```bash
arazzo-maestro test gen perf examples/shop.arazzo.yaml -o dist/ \
  --vus=10 --duration=30s \
  --threshold='http_req_duration=p(95)<500' --threshold='http_req_failed=rate<0.01'
# → wrote dist/perf/k6/shop/happy-path-checkout.k6.js
# → wrote dist/perf/k6/shop/payment-refused-path.k6.js
```

The load profile and thresholds are not part of Arazzo, so they come from flags and land in the script's exported `options`. Each `--threshold` is a k6 `metric=expression` (repeatable); a bare `expression` defaults the metric to `http_req_duration`. Unless you pass a `checks` threshold, the script sets `checks: ["rate==1"]`, so `k6 run` fails (exit code 99) as soon as one check fails; relax it with e.g. `--threshold 'checks=rate>0.95'`. As in Hurl, an iteration stops at the first step whose checks fail (the spec's default `onFailure` behaviour is to break and return), so later steps never run on a broken chain. Likewise, when an output a step captures is missing from the response (absent field or header), its `<stepId>: output <name>` check fails and the iteration stops there, as Hurl stops at a failed capture: no later request is built from `undefined`. The generated script reads its target from the `BASE_URL` environment variable (default: the OpenAPI `servers:` URL) and each workflow input from a same-named variable, so the same script runs anywhere:

```bash
k6 run -e BASE_URL=https://staging.example.com -e productId=p-001 \
  dist/perf/k6/shop/happy-path-checkout.k6.js
```

Workflow steps become `http.request(...)` calls, outputs become captures (`res.json(...)`, `res.status`, a case-insensitive response header read) chained into later steps, and success criteria become `check()` predicates as described in [Success criteria](#success-criteria) (other conditions are emitted as comments rather than guessed at). Runtime expressions inside a request body are substituted too (`"$inputs.productId"` becomes the `productId` constant; the e2e generator emits `{{productId}}`, unquoted when the input's declared type is numeric or boolean), as is the spec's embedded form: `"Bearer {$inputs.token}"` becomes a JS template literal in k6 and `"Bearer {{token}}"` in Hurl. Payload `replacements` are applied (JSON-pointer target) before substitution, in both generators; a `jsonpath` or `xpath` target is left out with a warning. A 1.1 Selector Object output with type `jsonpointer` is captured like the equivalent `#/` expression; a `jsonpath` one stays an unsupported comment in k6 (`res.json()` takes gjson paths, not JSONPath). Only whole-string expressions and braced `{$expr}` occurrences resolving to a declared input or earlier step output are substituted; anything else stays a literal. k6 constants are assigned at declaration time in one table: when two names sanitise to the same JS identifier (`user.name` vs `user_name`), or a name is a JS global the script calls (`JSON`, `Number`, `encodeURIComponent`...), the later one gets a numeric suffix (`user_name_2`) so each input keeps its own environment variable, and references translate by exact Arazzo name, never by identifier coincidence.

The perf-only flags (`--vus`, `--duration`, `--threshold`) live on `test gen perf` so `test gen perf --help` documents exactly what makes sense for load testing; `test gen e2e --help` stays focused on functional concerns. Both subcommands share the same underlying workflow IR, so adding a new format is a per-template change, not a CLI redesign.

## Remote OpenAPI sources

Sources are loaded from local files by default and no request is ever sent. To fetch a contract published over HTTPS, opt in explicitly; the same flags exist on `lint`, `test gen e2e`, `test gen perf` and `test run e2e`:

```sh
arazzo-maestro test gen e2e workflow.arazzo.yaml -o dist/ --allow-remote
```

| Flag | Default | Meaning |
|---|---|---|
| `--allow-remote` | `false` | Fetch `https://` sources |
| `--remote-max-size` | `2MiB` | Maximum response size (bytes, `KiB` or `MiB`) |
| `--remote-timeout` | `5s` | Timeout for fetching one source |
| `--remote-max-redirects` | `2` | Redirects followed (`0` follows none) |

Plain `http://` sources, and redirects leaving HTTPS, are always refused. TLS certificates are verified with Go's defaults and cannot be skipped. A source, or a redirect, that resolves to a link-local address (cloud metadata endpoints such as `169.254.169.254`), an unspecified or a multicast address is refused; loopback and private networks stay reachable for internal contract hosts. A tuning flag without `--allow-remote` is a usage error. A fetched contract is parsed exactly like a local one: external `$ref`s are not followed, and nothing is cached (each run fetches again).

## Where does test data come from?

Three layers, demonstrated by [`auth.arazzo.yaml`](../examples/auth.arazzo.yaml):

1. **Run-time inputs.** Workflow `inputs` become Hurl variables and k6 environment variables; secrets never live in the YAML, they come from your shell or CI secret store:

   ```bash
   arazzo-maestro test run e2e examples/auth.arazzo.yaml --base-url https://staging.example.com \
     --variable username=demo --variable password="$ORDERS_PASSWORD"
   k6 run -e BASE_URL=https://staging.example.com -e username=demo -e password="$ORDERS_PASSWORD" \
     dist/perf/k6/auth/authenticated-order-lookup.k6.js
   ```

2. **Captured outputs.** Authentication is just a step: the login response token is captured and chained into later headers (`Bearer {$steps.login.outputs.token}` becomes `Bearer {{login_token}}` in Hurl and a JS template literal in k6).

   When the OpenAPI contract declares `security` for an operation and the step sends no matching credential, the generators add it, read from an input named after the security scheme (declared as a required input, so it is listed in the file header and passed like any other: `--variable bearerAuth=...`, `-e bearerAuth=...`). When a second source uses the same scheme name, its input is prefixed with the source name (`orders_bearerAuth`; `_` first when the source name starts with a digit, as in `_2api_bearerAuth`, then `_2`, `_3`... while the name is taken by another source; a workflow input of that name is reused). A credential the step sets explicitly always wins, and `security: []` or an optional `{}` alternative adds nothing.

   | `securitySchemes` entry | Sent as |
   |---|---|
   | `http` `bearer`, `oauth2`, `openIdConnect` | `Authorization: Bearer {{scheme}}` (obtaining an OAuth token is not generated) |
   | `http` `basic` | `Authorization: Basic {{scheme}}`, the input holding `base64(user:password)` |
   | `apiKey` in `header` / `query` / `cookie` | that header, query parameter or cookie |
   | anything else (`mutualTLS`, `http digest`, undeclared scheme, or a scheme name that is not a valid variable name such as `api-key`) | nothing, a `credential not sent:` comment names it |
3. **Self-provisioned data.** Values that must exist server-side are derived from earlier responses (the order id comes from the listing step), so the scenario carries its own fixtures to any environment.
