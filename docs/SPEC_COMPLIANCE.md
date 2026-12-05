# Arazzo specification compliance

Honest, field-by-field status of `arazzo-maestro` against the official
[Arazzo 1.1.0 specification](https://spec.openapis.org/arazzo/latest.html),
audited section by section on 2026-06-05, matrix kept current through
the spec-compliance wave (PRs #78 to #90, merged 2026-07). Tracking
issue [#58](https://github.com/emmanuelperu/arazzo-maestro/issues/58)
is closed.

How to read the columns: **Parse** is the typed model the renderer and
the test generators consume; **Lint** distinguishes the embedded
official JSON Schema pass (1.0 and 1.1 embedded, selected by `arazzo`
version) from the hand-rolled semantic passes; **Render** is the `view`
pages (the `--format mermaid` flowchart is a second, theme-agnostic
target); **TestGen** covers both the Hurl and k6 generators. Verdicts:

- ✅ full: behaves as the spec requires
- 🟡 partial: the common cases work, documented limits remain
- 😶 dropped: accepted without error, then silently ignored downstream
- ❌ missing: not implemented
- ⛔ non-compliant: spec-valid input is rejected or corrupted

## Summary of known non-compliances

These actively reject or corrupt spec-valid documents, ranked by impact:

| Gap | Issue |
|---|---|
| Dotted names translate in k6 but are declined in Hurl: hurl reads `{{a.b}}` as member access, so a dotted name cannot become a Hurl variable (tool limitation, noted in the generated header) | [#49](https://github.com/emmanuelperu/arazzo-maestro/issues/49), closed: Hurl limitation |

Resolved non-compliances: 1.1 structural schema rejections (#47),
`retryAfter` unit and `retryLimit` default (#41), cookie and
querystring parameters omitted from generated tests (#48), whole-body
`$response.body` capture (#49), untranslatable inline expressions now
flagged with a named comment instead of shipping verbatim (#56).

## Document-level objects

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `arazzo` version 1.0.x / 1.1.x | ✅ | ✅ | n/a | n/a | ✅ | Selects embedded official 1.0 or 1.1 schema |
| `$self` (1.1) | ❌ | 😶 accepted | ❌ | ❌ | 😶 | Accepted structurally since #47; no base-URI / identity-based reference resolution |
| `info` | ✅ | ✅ | 🟡 | n/a | 🟡 | `description` and `version` parsed but never rendered |
| `sourceDescriptions` | ✅ | ✅ | ❌ | 🟡 | 🟡 | Never rendered; `type: arazzo` sources accepted but never resolved; `type: asyncapi` sources have their local file checked, their content is not parsed; HTTPS URLs fetched only with the opt-in `--allow-remote` ([#106](https://github.com/emmanuelperu/arazzo-maestro/issues/106)), plain HTTP always rejected; generated tests read one base URL per `openapi` source when a workflow calls several ([#128](https://github.com/emmanuelperu/arazzo-maestro/issues/128)) |
| `components` + Reusable Objects | ✅ | ✅ refs checked | ✅ inlined | ✅ inlined | 🟡 | `parameters`/`successActions`/`failureActions` parsed, `$components.*` references inlined at parse time (`value` override honoured), dangling/malformed/kind-mismatched refs linted, unresolved entries surfaced instead of blank (#52); reusable `inputs` schemas still schema-only (not covered by the closed [#57](https://github.com/emmanuelperu/arazzo-maestro/issues/57)) |
| `x-` extensions | 😶 | ✅ | ❌ | ❌ | 🟡 | Accepted, never surfaced |

## Workflow object

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `workflowId` | ✅ | ✅ uniqueness | ✅ | ✅ | ✅ | SHOULD-pattern not enforced (spec allows) |
| `summary` / `description` | ✅ | ✅ | ✅ | ✅ | ✅ | CommonMark rendered as plain text |
| `inputs` (JSON Schema 2020-12) | 🟡 | ✅ schema | ✅ | ✅ | 🟡 | `required` carried through (render marker + generator doc-comment) and nested object properties flattened to dotted names for declaration (#57); arrays/items, enums and `$ref` remain schema-only |
| `dependsOn` | ✅ | ✅ targets | ✅ Start block | n/a | ✅ | Each entry checked as a local workflowId or $sourceDescriptions form; rendered with links to local workflows (#50) |
| `steps` | ✅ | ✅ | ✅ | ✅ | ✅ | |
| `successActions` / `failureActions` (workflow-level) | ✅ | ✅ once at workflow level | ✅ badged per step | n/a | ✅ | Merged into every step at parse time with the per-step override-by-name rule; inherited copies badged `workflow` (#50) |
| `parameters` (workflow-level) | ✅ | ✅ once at workflow level | ✅ badged per step | ✅ | ✅ | Merged into every step at parse time (override by name+in); workflow-wide params now reach every generated request (#50) |
| `outputs` | ✅ | ✅ refs | ✅ | n/a | 🟡 | Selector Object form coerced to string |

## Step object and request body

| Element | Parse | Lint | Render | TestGen | Verdict | Notes |
|---|---|---|---|---|---|---|
| `stepId` | ✅ | ✅ uniqueness | ✅ | ✅ | ✅ | |
| `operationId` (short + qualified) | ✅ | ✅ cross-file | ✅ | ✅ | ✅ | |
| `operationPath` | ✅ | ✅ cross-file | ✅ decoded method+path | ✅ | ✅ | JSON pointer resolved against the named source, the target operation needs no operationId (#53) |
| `workflowId` (nested workflow) | ✅ | ✅ ref checked | ✅ workflow tag + link | 🟡 explicit skip | 🟡 | Generators emit a named not-supported comment and no request; nested execution stays roadmap (#54) |
| `channelPath` (1.1, AsyncAPI) | ✅ | 🟡 form + source type | ✅ channel name | 🟡 explicit skip | 🟡 | `{$sourceDescriptions.<name>.url}#/channels/<channel>` on a declared `asyncapi` source; the channel itself is not resolved and lint says so in a warning ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)) |
| Operations on an `asyncapi` source (`operationId` / `operationPath`) | ✅ | 🟡 warning | ✅ | 🟡 explicit skip | 🟡 | Accepted with a "not checked" warning: AsyncAPI documents are not parsed ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)) |
| `action` (1.1, `send` / `receive`) | ✅ | ✅ enum + applicability | ✅ step tag | 🟡 explicit skip | 🟡 | Warned when the step does not target an `asyncapi` source; generators emit a named not-supported comment and no request (Hurl and k6 scripts speak HTTP only) |
| `correlationId` (1.1) | ✅ | ✅ | ✅ | ❌ | 🟡 | Warned unless `action: receive`, per the spec; `$steps` references checked |
| `timeout` (1.1) | ✅ | ✅ schema | ✅ `N ms` | ❌ | 🟡 | Not translated to a Hurl or k6 timeout |
| Step `dependsOn` (1.1) | ✅ | ✅ refs checked | ✅ | n/a | ✅ | Current-workflow `stepId`, `$workflows.<id>.steps.<id>` and `$sourceDescriptions.<name>.<id>.steps.<id>` forms; generated scripts run steps in document order |
| `parameters` | ✅ | ✅ schema | ✅ | ✅ | 🟡 | All five `in` locations emitted (cookie as `[Cookies]`/`cookies:`, querystring appended to the URL); Reusable entries inlined at parse time (#52); `in` conditional rule unvalidated |
| `requestBody.contentType` / `payload` | ✅ | ✅ | ✅ | ✅ | ✅ | Whole-string and embedded `{$expr}` substitution; an omitted `contentType` defers to the operation's declared type, and a real `Content-Type` header reaches the request (#66) |
| `requestBody.replacements` | ✅ | 😶 schema-only | ✅ shown | ✅ applied | ✅ | JSON-pointer target applied to the payload before expression substitution; unresolved targets flagged (#55) |
| `successCriteria` | ✅ | ✅ | ✅ | ✅ | ✅ | `context` and `type` carried through, incl. the Expression Type Object in both its flat (official schema) and nested (spec prose) forms; rendered as badges, named in generator comments, `context` references linted (#51) |
| `onSuccess` / `onFailure` | ✅ | ✅ targets + criteria | ✅ | n/a | 🟡 | Mutual exclusivity stepId/workflowId only schema-checked; generators poll a step on a `retry` targeting itself (Hurl `[Options] retry`, k6 loop; retry `criteria` honoured in k6, approximated in Hurl) (#132); `goto`/`end` and retries on another step are not generated |
| `outputs` | ✅ | ✅ | ✅ | ✅ | ✅ | |

## Criteria and actions

| Element | Status | Notes |
|---|---|---|
| Criterion `condition` (simple grammar) | 🟡 | Both generators assert `$statusCode`, `$response.body[#/ptr]` and `$response.header.<name>` compared with a literal (case-insensitive strings, numeric strings coerced for ordering, per the spec); `&&`, `\|\|`, grouping and expression right-hand sides stay explicit `not checked:` comments (never guessed), counted in each file's header (#132) |
| Criterion `context` / `type` (`simple`/`regex`/`jsonpath`/`xpath`) | ✅ | Schema enforces "context required with type"; both carried through the model, rendered, and named in untranslated-criterion comments; typed criteria are never translated as the simple grammar (#51) |
| Expression Type Object versions | ✅ | 1.1 values `rfc9535` and `jsonpointer`/`rfc6901` accepted since #47 (per the spec's Expression Type table, xpath versions stay 10/20/30); carried through the model and rendered, in both the schema's flat form (`version` next to `type`) and the spec prose's nested form (#51) |
| `retryAfter` | ✅ | Decimal seconds end to end (model `float64`, rendered `after Ns`) |
| `retryLimit` | ✅ | Rendered `× N`, or the spec default `× 1` when unspecified; an explicit `0` is distinguished |

## Runtime expressions (ABNF)

| Form | Linter | Renderer | TestGen | Verdict |
|---|---|---|---|---|
| `$inputs.name`, `$steps.id.outputs.name` | ✅ existence + ordering | ✅ | ✅ | ✅ |
| `$inputs.name#/ptr`, `$steps...outputs.name#/ptr` | ✅ existence + ordering | ✅ highlighted | Step outputs: ✅ derived capture folding the pointer into the source jsonpath (Hurl) / JS navigation of the parsed value (k6). Inputs: ✅ per-reference parse in k6; flagged in Hurl, which has no render-time sub-access on a variable (verified against hurl 8.0.1) | 🟡 (#49) |
| `$response.body#/ptr` (captures) | n/a | ✅ | ✅ | ✅ |
| `$response.body` (whole body) | n/a | ✅ | ✅ `jsonpath "$"` / `res.json()` | ✅ |
| `$statusCode` | n/a | ✅ | ✅ captures + checks (Hurl and k6) | ✅ |
| Embedded `{$expr}` in strings | n/a | ✅ | ✅ (declared `$inputs`/`$steps` only) | 🟡 |
| `$response.header/...`, `$request.*` (captures) | n/a | ✅ | 🟡 explicit `unsupported` marker | 🟡 |
| `$url`, `$method`, `$request.*`, `$message.*`, `$outputs.*`, `$workflows.*`, `$components.*`, `$self` (inline) | ❌ | 🟡 highlighted if `$`-prefixed | ✅ named `unsupported` comment by the request | ✅ #56 |
| Names containing dots (legal per ABNF `identifier`) | ❌ | ✅ | 🟡 k6 translates, Hurl flags (no dotted var) | 🟡 Hurl limitation, noted in the generated header ([#49](https://github.com/emmanuelperu/arazzo-maestro/issues/49), closed) |
| Expression grammar validation | ❌ | n/a | n/a | ❌ no ABNF validation pass exists |

AsyncAPI steps are parsed, linted for form and rendered (see
[`order-events.arazzo.yaml`](../examples/order-events.arazzo.yaml)); the
AsyncAPI document itself is not resolved and no message is generated
([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75)).

## Embedded 1.1 schema overrides

The embedded Arazzo 1.1 JSON Schema (`2026-04-15`) has open upstream
discrepancies with the 1.1 specification text. `internal/linter/schema.go`
applies minimal load-time overrides where the schema would otherwise reject
spec-valid documents, so each can be removed once fixed upstream:

- [OAI/Arazzo-Specification#558](https://github.com/OAI/Arazzo-Specification/issues/558):
  `expression-type-object` drops `version` from `required` so it remains
  optional with a type-based default as specified.
- [OAI/Arazzo-Specification#559](https://github.com/OAI/Arazzo-Specification/issues/559):
  `parameter-object.value` restores `object` alongside primitive types and
  `selector-object` (via `anyOf`).
- [OAI/Arazzo-Specification#612](https://github.com/OAI/Arazzo-Specification/issues/612):
  `payload-replacement-object.value` widens literal types to any JSON value
  alongside `selector-object` (via `anyOf`).
- [OAI/Arazzo-Specification#611](https://github.com/OAI/Arazzo-Specification/issues/611):
  `parameter-object.in` in the published 1.1 schema includes `channel` in
  addition to the five spec-listed locations (`path`, `query`, `querystring`,
  `header`, `cookie`); no override is needed because it does not reject any
  spec-valid value.
- Go RE2 compatibility: `step-object-base.properties.dependsOn` uses the
  ECMA-262 negative lookahead `^(?!\$).+$`, which Go's stdlib `regexp`
  rejects; `patchArazzo11Schema` rewrites it at load time to the equivalent
  RE2 pattern `^[^$\n].*$` while keeping the embedded JSON verbatim.

## Out of scope by design

- Executing workflows (we generate tests; runners exist elsewhere)
- Plain HTTP source URLs, and HTTPS ones unless `--allow-remote` is passed (offline-first eco-design rule; documented)

## Method

Six parallel reviews against the official spec text
(`OAI/Arazzo-Specification`, `versions/1.1.0.md`), one per area:
document objects, workflow object, step + request body, criteria +
actions, runtime-expression ABNF, parameters + documentation claims.
Every ⛔ above was verified against the embedded schema or by executing
the code, not inferred. Corrections welcome: file an issue with the
`spec-compliance` label.
