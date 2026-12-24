# Generated code and untrusted input

> **Guiding principle**: an Arazzo document is untrusted input. Every
> name, id, expression and value in it may end up inside a Hurl file, a
> JavaScript file, a Mermaid label, an HTML page or a file path. The
> shipped examples never contain hostile values, so passing on them
> proves nothing about escaping.

## Rules

### G1, Escape for the target language, at the point of emission

A value copied from the document into generated output is escaped for
that output: Hurl syntax (backtick fences, `#`, `{{`, newlines), a
JavaScript identifier or string literal, a Mermaid label, HTML (the
`html/template` context does it; `template.HTML` only wraps a string
whose document parts already went through `html.EscapeString`, as
`renderValue` and `renderPayload` do in `internal/renderer`).

### G2, Generated identifiers never collide

A name derived from the document (a Hurl variable, a k6 `const`, a
check key) must not collide with a language keyword (`default`,
`delete`, `new`...), with a helper the generator emits, or with
another derived name. Two inputs that sanitise to the same identifier
get distinct names.

### G3, Ids that become paths stay inside the output directory

A `workflowId` or any other document value used as a file name goes
through `model.Workflow.FileName` (or an equivalent check): no path
separator, no dot-only name, no control character, `filepath.IsLocal`
must hold.

### G4, Parsing survives hostile YAML

Cyclic aliases, alias bombs (expansion capped in `internal/parser`),
more than 8 MiB of text repeated through aliases, nesting past 128
levels, more than 100,000 inherited parameter copies and unexpected node
kinds return an error, never a panic or a stack overflow. A workflow page
`view` would write past 64 MiB (HTML, Mermaid or Markdown) is refused.
Input files have no size cap today; remote sources do (G5).

### G5, No network access by default

`lint`, `view` and `test gen` read local files only. Remote
`sourceDescriptions` are fetched only behind `--allow-remote`, over
HTTPS, within the `--remote-max-size`, `--remote-timeout` and
`--remote-max-redirects` limits (defaults in
`oasresolver.DefaultRemoteOptions`). `test run e2e` sends requests to
the `--base-url` the user gives, by design. Tests use local `httptest`
servers, never a public endpoint.

### G6, Every generator change ships a hostile-input test

Next to the happy-path test, add cases with odd values: reserved words,
names that collide after sanitising, `..` and `/` in ids, backticks,
`#`, quotes, newlines, `{{`, non-ASCII. Existing examples to extend:
`internal/hurlgen/hostile_test.go`, `internal/k6gen/hostile_test.go`,
`TestGenerateEscapesHostileLabels` in `internal/mermaidgen`,
`TestParseBytesRejectsHostileAliases` in `internal/parser`. Then check
the output parses in its tool (see [`testing.md`](./testing.md) V3).

## Checklist

- [ ] G1: every document value reaching an output is escaped for that output
- [ ] G2: derived identifiers checked against keywords, helpers and each other
- [ ] G3: no document value used as a path without `FileName` or equivalent
- [ ] G6: a hostile-input test exists for the changed generator or writer
