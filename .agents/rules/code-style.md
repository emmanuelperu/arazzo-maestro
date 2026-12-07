# Code conventions

## Language

- **All documentation in this repo is written in English.** README,
  the local `Plan.md` when present, files in this directory, inline
  Markdown, everything that gets committed. Reason: open source
  project, international audience.
- **Code, identifiers, and comments**: English (this was already the
  case).
- **User-facing CLI messages**: English.
- Conversations with the user can happen in any language, only
  committed artefacts must be English.

## Go

- `gofmt` is non-negotiable (enforced by the golangci-lint formatter)
- `goimports` for import ordering
- `go vet` and `golangci-lint` (v2, config in `.golangci.yml`, version
  pinned in `.github/workflows/ci.yml`) must pass
- Errors: `fmt.Errorf("context: %w", err)` to wrap; no panics on the
  normal path (only for impossible invariants)
- Tests: table-driven when several similar cases exist, otherwise one
  `t.Run` per case
- No external test framework or assertion library: stdlib `testing`

## Comments

- Default: **don't comment**. Identifier names should speak for
  themselves.
- Comment only when the **why** is non-obvious: subtle invariant,
  workaround for an external bug, hidden constraint.
- Go doc comments only for exported symbols, short (one sentence),
  starting with the symbol name (`// FooBar does …`).
- No `// TODO:` without an associated ticket.

## Structure

- Standard Go layout (`cmd/`, `internal/`)
- One package per clear responsibility (e.g. `parser`, `linter`,
  `renderer`, `hurlgen`; the full map is in AGENTS.md)
- Business structs live in `internal/model`; other packages consume
  them without mutating
- No catch-all `internal/utils`

## Tests

- Cover happy paths plus at least one error case per public function
- No golden file for the HTML rendering: a change to the rendered page
  is compared by hand (see the AGENTS.md pitfalls). The checked-in
  `examples/generated/` tree is the golden output of the test generators
- Generators and file writers also get hostile-input tests, see
  [`generated-code.md`](./generated-code.md)
- End-to-end CLI tests live in `cmd/.../*_test.go`

## CSS and HTML in `docs/`

- The landing pages are hand-written CSS with no build step, so nothing
  prunes a selector for us. Every change to a page ends with a cleanup
  pass: a selector with no matching element, a class with no rule, a
  property declared twice, a keyframe nothing runs. Delete them, do not
  keep them "in case" (git has them)
- Quick check: for every class named in `<style>`, grep the markup for
  it, and for every `class="..."` in the markup, grep the stylesheet

## Git

- No automatic `Co-Authored-By`
- One commit = one intent (no mixing refactor + feature)
- Messages: imperative present, subject ≤ 70 characters
- Check the current branch before committing; never directly on `main`
  for a feature

## Dependencies

- Adding a dependency requires a justification in the commit message
- Prefer the stdlib when the effort gap is < 50 lines
- No cgo (see eco-design rule R6)
