# Arazzo specification compliance

Honest, field-by-field status of `arazzo-maestro` against the official
[Arazzo 1.1.0 specification](https://spec.openapis.org/arazzo/latest.html),
audited section by section on 2026-06-05, matrix updated with each
change that moves a cell since. Tracking
issue [#58](https://github.com/emmanuelperu/arazzo-maestro/issues/58)
is closed.

How to read the columns: **Parse** is the typed model the renderer and
the test generators consume; **Lint** distinguishes the embedded
official JSON Schema pass (1.0 or 1.1, picked by the `arazzo` version) from the hand-rolled
semantic passes; **Render** is the `view` output, primarily the HTML
pages (the `--format mermaid` flowchart and the `--format markdown`
description, its `llms.txt` index and the `--format mcp` tool definitions are theme-agnostic secondary targets); **TestGen** covers both the Hurl and k6 generators, tested with [these versions](TEST_GENERATION.md#tool-versions). Verdicts:

- ✅ full: behaves as the spec requires
- 🟡 partial: the common cases work, documented limits remain
- 😶 dropped: accepted without error, then silently ignored downstream
- ❌ missing: not implemented
- ⛔ non-compliant: spec-valid input is rejected or corrupted

## Summary of known non-compliances

These actively reject or corrupt spec-valid documents, ranked by impact:

| Gap | Issue |
|---|---|
| The published 1.1 schema requires `action` on a `channelPath` step, although the spec does not mark it REQUIRED; not overridden | upstream schema |
| The published 1.1 schema refuses `operationPath` together with `action`, the form of the spec's own AsyncAPI example; not overridden | [OAI#657](https://github.com/OAI/Arazzo-Specification/issues/657) |
| Dotted names translate in k6 but are declined in Hurl: hurl reads `{{a.b}}` as member access, so a dotted name cannot become a Hurl variable (tool limitation, noted in the generated header) | [#49](https://github.com/emmanuelperu/arazzo-maestro/issues/49), closed: Hurl limitation |

Resolved non-compliances: 1.1 structural schema rejections (#47, then the official 1.1 schema in #112),
`retryAfter` unit and `retryLimit` default (#41), cookie and
querystring parameters omitted from generated tests (#48), whole-body
`$response.body` capture (#49), untranslatable inline expressions now
flagged with a named comment instead of shipping verbatim (#56).

## Document-level objects

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `arazzo` version 1.0.x / 1.1.x | ✅ | ✅ | n/a | n/a | ✅ | Picks the embedded official 1.0 or 1.1 schema (#112), see [1.1 schema overrides](#embedded-11-schema-overrides) |
| `$self` (1.1) | ❌ | 😶 accepted | ❌ | ❌ | 😶 | Accepted structurally since #47; no base-URI / identity-based reference resolution |
| `info` | ✅ | ✅ | 🟡 | n/a | 🟡 | `description` rendered only as the `llms.txt` quote of `view --format markdown` when `summary` is absent; `version` parsed but never rendered |
| `sourceDescriptions` | ✅ | ✅ | 🟡 | 🟡 | 🟡 | `name` uniqueness linted (the schema's `uniqueItems` only compares whole entries); rendered as the loaded source names in the page header, and each step shows the method and path resolved from its local OpenAPI source (#154); the descriptions themselves are not rendered; `type: arazzo` sources accepted but never resolved; local `type: asyncapi` sources are read for their root `operations` and `channels` (AsyncAPI 3.x; a 2.x document or an HTTPS AsyncAPI source keeps its references with a "not checked" warning) ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)); HTTPS URLs fetched only with the opt-in `--allow-remote` ([#106](https://github.com/emmanuelperu/arazzo-maestro/issues/106)), plain HTTP always rejected; generated tests read one base URL per `openapi` source when a workflow calls several ([#128](https://github.com/emmanuelperu/arazzo-maestro/issues/128)) |
| `components` + Reusable Objects | ✅ | ✅ refs checked | ✅ inlined | ✅ inlined | 🟡 | `parameters`/`successActions`/`failureActions` parsed, `$components.*` references inlined at parse time (`value` override honoured), dangling/malformed/kind-mismatched refs linted, unresolved entries surfaced instead of blank (#52); reusable `inputs` schemas still schema-only (not covered by the closed [#57](https://github.com/emmanuelperu/arazzo-maestro/issues/57)), except in `view --format mcp`, which inlines `$ref: '#/components/inputs/<name>'` into the tool `inputSchema` (#186) |
| `x-` extensions | 😶 | ✅ | ❌ | ❌ | 🟡 | Accepted, never surfaced |

## Workflow object

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `workflowId` | ✅ | ✅ uniqueness + pattern | ✅ | ✅ | ✅ | A control character is an error (it would break a line of a generated file), and `view` refuses such an id as a file name (#210); any other id outside the recommended `[A-Za-z0-9_\-]+` (a SHOULD) is a warning (#175) |
| `summary` / `description` | ✅ | ✅ | ✅ | ✅ | ✅ | CommonMark rendered as plain text |
| `inputs` (JSON Schema 2020-12) | 🟡 | ✅ schema | ✅ | ✅ | 🟡 | `required` carried through (render marker + generator doc-comment) and nested object properties flattened to dotted names for declaration (#57); arrays/items, enums and `$ref` remain schema-only (`view --format markdown` says the inputs come from a schema it does not expand and shows a `$ref` raw; `view --format mcp` writes the whole schema as authored as the tool `inputSchema`, `#/components/inputs/` refs inlined, other refs kept with a warning) |
| `dependsOn` | ✅ | ✅ targets + cycles | ✅ Start block | n/a | ✅ | Each entry checked as a local workflowId or $sourceDescriptions form (a source declared with a type other than `arazzo` is rejected); cycles between local workflows reported; rendered with links to local workflows (#50) |
| `steps` | ✅ | ✅ | ✅ | ✅ | ✅ | |
| `successActions` / `failureActions` (workflow-level) | ✅ | ✅ once at workflow level | ✅ badged per step | n/a | ✅ | Merged into every step at parse time with the per-step override-by-name rule; inherited copies badged `workflow` (#50) |
| `parameters` (workflow-level) | ✅ | ✅ once at workflow level | ✅ badged per step | ✅ | ✅ | Merged into every step at parse time (override by name+in); workflow-wide params now reach every generated request (#50); duplicates in the list (same `name` and `in`, header names case-insensitive per RFC 9110, references resolved first) are an error (#211) |
| `outputs` | ✅ | ✅ refs | 🟡 | n/a | 🟡 | 1.1 Selector Object parsed (`context`, `selector`, `type`) and its `context` linted; not rendered |

## Step object and request body

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `stepId` | ✅ | ✅ uniqueness + pattern | ✅ | ✅ | ✅ | A control character is an error (it would break a line of a generated file); any other id outside the recommended `[A-Za-z0-9_\-]+` (a SHOULD) is a warning (#175) |
| `operationId` (short + qualified) | ✅ | ✅ cross-file | ✅ | ✅ | ✅ | A short operationId resolves against the only non `arazzo` source; with several non `arazzo` sources the qualified form is required, as the spec says (#211) |
| `operationPath` | ✅ | ✅ cross-file | ✅ decoded method+path | ✅ | ✅ | JSON pointer resolved against the named source, the target operation needs no operationId (#53) |
| `workflowId` (nested workflow) | ✅ | ✅ ref checked | ✅ workflow tag + link | 🟡 explicit skip | 🟡 | Generators emit a named not-supported comment and no request; nested execution stays roadmap (#54) |
| `channelPath` (1.1, AsyncAPI) | ✅ | ✅ cross-file | ✅ channel name | 🟡 explicit skip | 🟡 | `{$sourceDescriptions.<name>.url}#/channels/<channel>` on a declared `asyncapi` source; the channel must be a key of the root `channels` of a local AsyncAPI 3.x document, otherwise an error; a 2.x document or an HTTPS source gets a "not checked" warning stating why ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)) |
| Operations on an `asyncapi` source (`operationId` / `operationPath`) | ✅ | ✅ cross-file | ✅ | 🟡 explicit skip | 🟡 | The `operationId` (short or qualified) must be a key of the root `operations` of a local AsyncAPI 3.x document, and an `operationPath` pointer must be `#/operations/<operationId>`; otherwise an error. An operation given as a `$ref` is found but its `action` is not compared. A 2.x document or an HTTPS source gets a "not checked" warning stating why ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)). The step is an AsyncAPI step even without `action`: `view` presents it as one and the generators emit a named not-supported comment and no request ([#217](https://github.com/emmanuelperu/arazzo-maestro/issues/217)) |
| `action` (1.1, `send` / `receive`) | ✅ | ✅ enum + applicability | ✅ step tag | 🟡 explicit skip | 🟡 | Warned when the step does not target an `asyncapi` source; when an `operationId` step (qualified, or short with a single non `arazzo` source) on an `asyncapi` source has none (the spec does not mark it REQUIRED, hence a warning; `operationPath` steps are exempt because the published 1.1 schema refuses `action` there, [OAI#657](https://github.com/OAI/Arazzo-Specification/issues/657)); and when it differs from the `action` of the AsyncAPI operation its `operationId` or `operationPath` names, worded as a possible perspective difference (workflow as client, AsyncAPI document as server) until [OAI#692](https://github.com/OAI/Arazzo-Specification/issues/692) settles it ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75), [#216](https://github.com/emmanuelperu/arazzo-maestro/issues/216)); generators emit a named not-supported comment and no request (Hurl and k6 scripts speak HTTP only) |
| `correlationId` (1.1) | ✅ | ✅ | ✅ | ❌ | 🟡 | Warned unless `action: receive`, per the spec; `$steps` references checked |
| `timeout` (1.1) | ✅ | ✅ schema | ✅ `N ms` | ❌ | 🟡 | Not translated to a Hurl or k6 timeout |
| Step `dependsOn` (1.1) | ✅ | ✅ refs + cycles | ✅ | n/a | ✅ | Current-workflow `stepId`, `$workflows.<id>.steps.<id>` and `$sourceDescriptions.<name>.<id>.steps.<id>` forms (`arazzo` sources only); a `$workflows` form naming the current workflow is warned (the spec names such steps by `stepId`); cycles across this document's steps reported; generated scripts follow the success path (see `onSuccess` / `onFailure`) and do not reorder steps for `dependsOn` |
| `parameters` | ✅ | ✅ schema + duplicates | ✅ | ✅ | 🟡 | All five `in` locations emitted (cookie as `[Cookies]`/`cookies:`, querystring appended to the URL; in Hurl, an entry with an empty name is left out with a `not sent:` comment, Hurl keys cannot be empty; in both generators, a header (parameter, apiKey credential or Content-Type) whose name is not an RFC 9110 token or whose value holds CR, LF or NUL is left out with a `not sent:` comment); Reusable entries inlined at parse time (#52); duplicates in a step's list (same `name` and `in`, header names case-insensitive, references resolved first) are an error, a step entry overriding a workflow one is not (#211); `in` conditional rule unvalidated |
| `requestBody.contentType` / `payload` | ✅ | ✅ | ✅ | ✅ | ✅ | Whole-string and embedded `{$expr}` substitution; an omitted `contentType` defers to the operation's declared type, and a real `Content-Type` header reaches the request (#66) |
| `requestBody.replacements` | ✅ | ✅ `$steps` refs in values | ✅ shown | ✅ applied | 🟡 | JSON-pointer target applied to the payload before expression substitution, a JSON text payload included (decoded first); unresolved targets flagged (#55); a 1.1 `targetSelectorType` of `jsonpath` or `xpath` is not evaluated: the generators leave that replacement out with a warning |
| `successCriteria` | ✅ | ✅ | ✅ | ✅ | ✅ | `context` and `type` carried through, incl. the Expression Type Object in the 1.1 nested form and the 1.0 schema's flat form (`version` next to `type`, rejected by the 1.1 schema, which has no criterion-level `version`); rendered as badges, named in generator comments, `context` references linted (#51) |
| `onSuccess` / `onFailure` | ✅ | ✅ targets + criteria | ✅ | 🟡 | 🟡 | Mutual exclusivity stepId/workflowId linted for every type (the schemas enforce it for `goto` only); 1.1 action `parameters` parsed and linted (`$steps` references, a `reference` to a missing `components.parameters` entry, duplicate names and an `in` field written on the action are errors; an `in` carried by a referenced component is a warning naming it, since the component may also serve steps, #211), never generated (the spec passes them to a `workflowId` target, which the generators do not invoke); generators poll a step on a `retry` targeting itself (Hurl `[Options] retry`, k6 loop; retry `criteria` honoured in k6, approximated in Hurl) (#132); generators follow the success path (#171): from the first step, the first `onSuccess` action without `criteria` decides (`goto` a `stepId` jumps forward or backward, `end` stops), no `onSuccess` action falls through to the next step; actions with `criteria` (or an unresolved reference) passed over before the deciding one are not evaluated, with a warning naming the step; steps off that path are not generated and named in the header; a step whose actions all have `criteria` continues in document order with a warning, a revisited step stops the path with a warning; `goto` to a `workflowId` stops the path with a warning (nested workflows unsupported, #54); `onFailure` `goto`/`end` and retries on another step are not executed; a step whose checks fail ends the run (Hurl) or the iteration (k6), the spec's default break and return |
| `outputs` | ✅ | ✅ | 🟡 | 🟡 | 🟡 | 1.1 Selector Object parsed (`context`, `selector`, `type`) and its `context` linted; not rendered; `$response.body[#/ptr]`, `$statusCode` and `$response.header.<name>` outputs are captured (#170), and a captured output missing from the response stops the test (a failed Hurl capture, a failed `output` check in k6); a Selector Object is generated when its `context` is `$response.body` and its type `jsonpointer` (both generators) or RFC 9535 `jsonpath` (Hurl only), other selectors stay unsupported comments |

## Criteria and actions

| Element | Status | Notes |
|---|---|---|
| Criterion `condition` (simple grammar) | 🟡 | Both generators assert `$statusCode`, `$response.body[#/ptr]` and `$response.header.<name>` compared with a literal (case-insensitive strings, numeric strings coerced for ordering, per the spec); top-level `&&` becomes one check per operand (#147); `\|\|`, `!`, grouping and expression right-hand sides stay explicit `not checked:` comments (never guessed), counted in each file's header (#132) |
| Criterion `context` / `type` (`simple`/`regex`/`jsonpath`/`xpath`) | ✅ | Schema enforces "context required with type"; both carried through the model, rendered, and named in untranslated-criterion comments; typed criteria are never translated as the simple grammar (#51); `regex` on `$statusCode`, `$response.body[#/ptr]` and `$response.header.<name>` becomes Hurl `matches` / a k6 `RegExp` check, and RFC 9535 `jsonpath` on `$response.body` a Hurl `exists` assert (non-empty nodelist), k6 having no evaluator; `xpath`, embedded `{$...}`, a jsonpath query holding `{{` or a non-printable character and a Hurl regex with an unescaped `{` that does not open a counted repetition, a nested `[` other than a POSIX class, or `\Q` stay comments; a control character in a Hurl regex is written as `\x{..}` (#147, #197, #200) |
| Expression Type Object versions | ✅ | 1.1 values `rfc9535` and `jsonpointer`/`rfc6901` accepted since #47 (per the spec's Expression Type table, xpath versions stay 10/20/30); carried through the model and rendered, in both the 1.0 schema's flat form and the 1.1 nested form (#51); the 1.1 Expression Type Object requires `version`, as the spec's fixed fields table does |
| `retryAfter` | ✅ | Decimal seconds end to end (model `float64`, rendered `after Ns`) |
| `retryLimit` | ✅ | Rendered `× N`, or the spec default `× 1` when unspecified; an explicit `0` is distinguished |

## Runtime expressions (ABNF)

| Form | Linter | Renderer | TestGen | Verdict |
|---|---|---|---|---|
| `$inputs.name`, `$steps.id.outputs.name` | ✅ `$steps`: existence + ordering; `$inputs`: a name missing from the top-level `properties` of the workflow `inputs` (inline or `#/components/inputs/<name>`) is a warning, none when that schema cannot be resolved, has no `properties`, or combines them with `allOf`, `oneOf`, `anyOf`, `$ref`, `patternProperties`, `dependentSchemas` or `if`, which may admit more names (#211) | ✅ | ✅ | ✅ |
| `$inputs.name#/ptr`, `$steps...outputs.name#/ptr` | ✅ as above, pointer ignored | ✅ highlighted | Step outputs: ✅ derived capture folding the pointer into the source jsonpath (Hurl) / JS navigation of the parsed value (k6). Inputs: ✅ per-reference parse in k6; flagged in Hurl, which has no render-time sub-access on a variable (verified against hurl 8.1.0) | 🟡 (#49) |
| `$response.body#/ptr` (captures) | n/a | ✅ | ✅ | ✅ |
| `$response.body` (whole body) | n/a | ✅ | ✅ `jsonpath "$"` / `res.json()` | ✅ |
| `$statusCode` | n/a | ✅ | ✅ captures + checks (Hurl and k6) | ✅ |
| Embedded `{$expr}` in strings | n/a | ✅ | ✅ (declared `$inputs`/`$steps` only) | 🟡 |
| `$response.header.<name>` (captures) | n/a | ✅ | ✅ Hurl `header "<name>"` / k6 `headerOf` (case-insensitive, RFC 9110); a non-token name (e.g. `Location#/a`) stays an explicit `unsupported` marker | ✅ (#170) |
| `$request.*` (captures) | n/a | ✅ | 🟡 explicit `unsupported` marker | 🟡 |
| `$url`, `$method`, `$request.*`, `$message.*`, `$outputs.*`, `$workflows.*`, `$components.*`, `$self` (inline) | ❌ | 🟡 highlighted if `$`-prefixed | ✅ named `unsupported` comment by the request | ✅ #56 |
| Names containing dots (legal per ABNF `identifier`) | ✅ `$steps` refs split on `.outputs.` | ✅ | 🟡 k6 translates, Hurl flags (no dotted var) | 🟡 Hurl limitation, noted in the generated header ([#49](https://github.com/emmanuelperu/arazzo-maestro/issues/49), closed) |
| Expression grammar validation | ❌ | n/a | n/a | ❌ no ABNF validation pass exists |

AsyncAPI steps are parsed, linted and rendered (see
[`order-events.arazzo.yaml`](../examples/order-events.arazzo.yaml)).
`lint` reads a local AsyncAPI 3.x document for its root `operations`
(with their `action`) and `channels`, and checks every `operationId`,
`operationPath` and `channelPath` against them
([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)); the
rest of the document (messages, `$ref`s, correlation ids) is not
checked. AsyncAPI 2.x documents and HTTPS AsyncAPI sources are not
read: their references keep a "not checked" warning. `view` and the
test generators do not read the AsyncAPI document, and no message is
generated. A step is an AsyncAPI step when it declares `channelPath` or
`action`, or when its `operationId` or `operationPath` targets a source
of type `asyncapi`.

## Embedded 1.1 schema overrides

The 1.1 schema is embedded verbatim as published (2026-04-15); `patchArazzo11Schema` (`internal/linter/schema.go`) changes it at load time only where it rejects documents the spec text allows, or cannot be compiled:

- Step `dependsOn`: the local-stepId pattern `^(?!\$).+$` uses a lookahead that Go's RE2 lacks; it becomes the equivalent `^[^$\n].*$`.
- Parameter `value` accepts any JSON value or a Selector Object (spec: Any \| {expression} \| Selector Object; the schema dropped `object`, which 1.0 allowed): [OAI#559](https://github.com/OAI/Arazzo-Specification/issues/559).
- Payload Replacement `value` likewise, reusing the upstream fix not yet published: [OAI#612](https://github.com/OAI/Arazzo-Specification/issues/612).

Upstream gaps that only make the schema more permissive than the spec (for example `channel` in the parameter `in` enum, [OAI#611](https://github.com/OAI/Arazzo-Specification/issues/611)) are left as published.

## Out of scope by design

- Executing workflows (we generate tests; runners exist elsewhere)
- Plain HTTP source URLs, and HTTPS ones unless `--allow-remote` is passed (offline-first eco-design rule; documented)

## Method

Six parallel reviews against the official spec text
(`OAI/Arazzo-Specification`, `versions/1.1.0.md`), one per area:
document objects, workflow object, step + request body, criteria +
actions, runtime-expression ABNF, parameters + documentation claims.
Every non-compliance listed above was verified against the embedded schema or by executing
the code, not inferred. Corrections welcome: file an issue with the
`spec-compliance` label.
