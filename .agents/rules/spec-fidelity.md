# Spec fidelity

> **Guiding principle**: specialists use this tool to probe the edges of
> the Arazzo specification. An honest, documented gap costs less
> credibility than a claim that half works.

## Rules

### S1, Cite the spec, do not recall it

Behaviour that implements or documents a spec rule is checked against
the text of the [Arazzo specification](https://spec.openapis.org/arazzo/latest.html)
(the version the document declares, 1.0.x or 1.1.x), read during the
work, not from memory. The PR description quotes the section it relies
on.

### S2, Schema and prose may disagree

The published JSON Schemas and the spec prose sometimes diverge. The
1.0 schema runs unmodified; every 1.1 override is listed in
[`docs/SPEC_COMPLIANCE.md`](../../docs/SPEC_COMPLIANCE.md) with the
spec text or upstream issue that justifies it. Do not add an override
without that entry, and never loosen the schema to make a document
pass.

### S3, Gaps are documented, not hidden

When a feature is partial, dropped or missing, say so in
`docs/SPEC_COMPLIANCE.md` (with the right verdict) in the same PR that
ships or discovers it. A field that is parsed then silently ignored is
a gap too. Docs and the landing page never claim more than the matrix.

### S4, Degrade visibly

When the CLI meets a construct it does not support, it warns or emits a
clearly marked comment in the generated output. It never emits a
plausible but wrong request, and a new change never drops a construct
silently. The existing 😶 dropped entries of `docs/SPEC_COMPLIANCE.md`
are known exceptions, not a precedent.

### S5, Check the version an external report ran against

Before acting on an external report, establish which release or commit
it used. Reproduce on current `main` before calling it a bug.

## Checklist

- [ ] S1: spec section read and quoted in the PR
- [ ] S2: no schema override without a SPEC_COMPLIANCE entry
- [ ] S3: SPEC_COMPLIANCE updated when coverage changed
- [ ] S4: unsupported input produces a warning or a marked comment
