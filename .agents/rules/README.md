# Project rules for agents

This directory holds the rules **every agent** (Claude Code, Cursor,
Copilot, Aider, …) must follow when coding in this project. Rules are
**non-negotiable** unless the maintainer explicitly overrides them,
with the rationale recorded in the PR that changes the rule.

Read these files **before** implementing anything touching HTML
output, templates, themes, generators, the linter, or external
dependencies.

## Index

| File | Scope |
|---|---|
| [`eco-design.md`](./eco-design.md) | Eco-design, minimise resources, requests, dependencies |
| [`accessibility.md`](./accessibility.md) | Accessibility, WCAG 2.2 AA target, HTML semantics, contrast |
| [`code-style.md`](./code-style.md) | Go conventions, language, comments |
| [`testing.md`](./testing.md) | Verification before a change is done: full local gate, generated tree, real tools, mocks |
| [`generated-code.md`](./generated-code.md) | Untrusted Arazzo input: escaping, collisions, paths, network, hostile tests |
| [`spec-fidelity.md`](./spec-fidelity.md) | Cite the spec, document gaps, degrade visibly |

## Priority

1. The rules in this directory
2. `docs/ROADMAP.md`, `docs/SPEC_COMPLIANCE.md` and, when present,
   the maintainer's local `Plan.md` (gitignored)
3. Implicit conventions of the existing code
4. The agent's global preferences

If a rule contradicts a user request, **flag the contradiction**
before acting, do not silently bypass a rule.
