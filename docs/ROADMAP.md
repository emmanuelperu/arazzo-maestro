# Roadmap

## Done

- [x] Bootstrap, parser, renderer, CLI
- [x] Theme system (light/dark + user `themes.yml` + WCAG audit)
- [x] Workflow page refresh: HTTP method and path resolved for every step, denser layout, criteria and routing restyled, `maestro` (default) and `maestro-linen` themes matched to the landing page ([#149](https://github.com/emmanuelperu/arazzo-maestro/issues/149))
- [x] Linter: JSON Schema + semantic rules + cross-file resolution
- [x] Visual identity: "Blueprint" (faint grid, navy + amber accent, schematic frames)
- [x] `onSuccess` / `onFailure` (incl. `retry` with `retryAfter` / `retryLimit`)
- [x] Retry-self CSS curved arrow, mobile fallback, anchor links on goto targets
- [x] `Makefile` + `examples/*.arazzo.yaml` convention (glob auto-pickup)
- [x] Step sub-section labels aligned to Arazzo spec vocabulary (`Parameters` / `Request Body` / `Success Criteria` / `Outputs`)
- [x] Second worked example: `checkout-branching.arazzo.yaml` with `goto` branching
- [x] OpenSSF Phase 1: CI (test + vet + golangci-lint + govulncheck), Scorecard, Dependabot, `SECURITY.md`, `CONTRIBUTING.md`
- [x] `Dockerfile` (`FROM scratch`) with `VERSION` build-arg
- [x] OpenSSF Phase 2: `goreleaser` (multi-OS binaries + Docker image), cosign-signed releases, first tag `v0.0.1`
- [x] OpenSSF Phase 3: actions pinned to commit SHAs, CodeQL SAST workflow, `FuzzParseBytes` for the parser, `repo_token` plumbed for a `SCORECARD_TOKEN` PAT (unlocks Branch-Protection check once the secret is set)
- [x] OpenAPI source parsing via `pb33f/libopenapi` (`internal/oasresolver`, replaces the hand-rolled YAML walk)
- [x] `test gen e2e` / `test run e2e`: Hurl generation, runner with `--base-url`, `--variable`, optional HTML report
- [x] `test gen perf`: k6 script generation with `--vus` / `--duration` / `--threshold`, runtime expressions substituted in request bodies
- [x] Landscape layout (`view --layout landscape`), portrait stays the default
- [x] Mermaid export (`view --format mermaid`): one `.mmd` flowchart per workflow
- [x] Spec-compliance wave (PRs #78 to #90): shared runtime-expression parser (`internal/expr`), requestBody `contentType` + `replacements` (`internal/payload`), `operationPath` resolution, honest degradation of `workflowId` steps, `components` reusable objects inlined at parse time, workflow-level `parameters`/`successActions`/`failureActions` defaults, `workflow.dependsOn` (parse + lint + render), criterion `context`/`type` badges, JSON-pointer sub-access on `$inputs`/`$steps` references
- [x] HTTPS `sourceDescriptions` behind the opt-in `--allow-remote` (bounded size, timeout and redirects; plain HTTP always refused) ([#106](https://github.com/emmanuelperu/arazzo-maestro/issues/106))
- [x] Tailwind CSS internalised: the classes the templates use are extracted at build time (`make css`) and embedded, so a rendered page makes no network request
- [x] AsyncAPI steps (Arazzo 1.1): `channelPath`, `action`, `correlationId`, `timeout` and step `dependsOn` parsed, linted and rendered, an event-driven example (`order-events.arazzo.yaml`), message steps skipped by the generators with a named comment ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75))
- [x] Generated tests assert the success criteria: simple conditions on `$statusCode`, `$response.body` and `$response.header` become Hurl asserts and k6 checks (case-insensitive strings, per the spec), the rest stays a counted `not checked:` comment ([#132](https://github.com/emmanuelperu/arazzo-maestro/issues/132), part 1)
- [x] `onFailure: retry` on the step itself becomes polling: Hurl `[Options] retry` / `retry-interval`, a k6 loop that checks only the last attempt ([#132](https://github.com/emmanuelperu/arazzo-maestro/issues/132), part 2)
- [x] Official Arazzo 1.1 JSON Schema embedded next to the 1.0 one and picked by version, with documented overrides for upstream schema gaps ([#112](https://github.com/emmanuelperu/arazzo-maestro/issues/112))
- [x] Hurl generation: literal `{{` in a JSON request body is escaped as `\u007b{`, so it no longer collides with Hurl templating; other bodies keep a warning comment ([#33](https://github.com/emmanuelperu/arazzo-maestro/issues/33))
- [x] Compound and typed success criteria checked: top-level `&&`, `regex` (Hurl and k6) and RFC 9535 `jsonpath` (Hurl) ([#147](https://github.com/emmanuelperu/arazzo-maestro/issues/147))
- [x] Credentials from OpenAPI `securitySchemes`: bearer, basic, OAuth2/OIDC tokens and API keys sent from an input named after the scheme when the step sends none ([#45](https://github.com/emmanuelperu/arazzo-maestro/issues/45))
- [x] One base URL per OpenAPI source for multi-API workflows: `{{baseUrl_<source>}}` / `BASE_URL_<source>`, repeatable `--base-url <source>=<url>`, a two-host example `travel.arazzo.yaml` ([#128](https://github.com/emmanuelperu/arazzo-maestro/issues/128))
- [x] Generated tests follow the success path: `onSuccess` `goto` / `end` decide which steps run, steps only reachable through `onFailure` or an off-path `goto` are named in a `not generated:` header line ([#171](https://github.com/emmanuelperu/arazzo-maestro/issues/171))
- [x] Test generation lints the document first: findings on stderr, warnings do not block, any lint error refuses to generate (and to run) with exit 1 ([#176](https://github.com/emmanuelperu/arazzo-maestro/issues/176))
- [x] No more false greens in generated tests: k6 runs fail on a failed check (default `checks: ["rate==1"]` threshold, the iteration stops at the first failed step or missing output), and `$response.header.<name>` outputs are captured and chained into later steps (Hurl `header`, case-insensitive read in k6) ([#170](https://github.com/emmanuelperu/arazzo-maestro/issues/170))
- [x] Hostile ids: Hurl comment lines escape every document value, and the linter rejects control characters in `stepId` / `workflowId` (error) and warns on ids outside the spec's recommended pattern; lint output escapes control characters from document values, so no finding line can be forged ([#175](https://github.com/emmanuelperu/arazzo-maestro/issues/175))

## Planned

- [ ] Reach OpenSSF Best Practices `passing` badge ([project 12929](https://www.bestpractices.dev/projects/12929), currently `in_progress`)
- [ ] Shrink the binary (~5 MB before libopenapi, ~20 MB after: its `index` package links the whole `net/http`/TLS stack for remote `$ref` support we deliberately refuse; `--allow-remote` now needs that stack too, so the gain would come from libopenapi itself)
- [ ] Nested workflow execution (`step.workflowId` rendering + honest test-gen degradation shipped; expanding/inlining the invoked workflow is not)
- [ ] Parallel-branch rendering for `workflow.dependsOn` (the field is parsed, linted and displayed; the diagram does not lay branches out in parallel)
- [ ] PNG / WebP export (pure-Go layout pass, no headless browser) ([#26](https://github.com/emmanuelperu/arazzo-maestro/issues/26))
- [ ] Deterministic caching of HTTPS sources (fetching itself shipped behind `--allow-remote`)
- [ ] Watch mode (`--watch`) using `fsnotify`
- [ ] AsyncAPI: resolve the AsyncAPI document (channels, operations, `action` matching) ([#75](https://github.com/emmanuelperu/arazzo-maestro/issues/75); the async step fields, an example and their rendering shipped)
