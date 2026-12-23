---
name: checking-docs-before-release
description: Use when preparing an arazzo-maestro release (tag, release notes) or before pushing a batch of edits to README, docs/, AGENTS.md or the landing page, when nothing has executed the documented commands and snippets for a while
---

# Checking docs before a release

## Overview

Docs drift silently because no machine runs them: the `Dockerfile` that
no workflow builds, the pre-commit recipe nobody installs, the landing
sentence written from memory of the product. Rendering checks (fonts,
overflow, a11y) do not catch a false sentence.

**Core principle:** every fact in the docs is either executed or grepped
against its source of truth before a release. A claim that cannot be
executed or grepped is reworded until it can.

## When to use

- Before tagging a release, after the code freeze
- Before pushing a branch that edits README.md, docs/, AGENTS.md or
  docs/index.html
- After an external review found a stale fact (there are always more)

Not for: rendering checks of the landing page (use the CDP probe), Go
code review.

## Procedure

1. Copy `release-check.md` (next to this file) to the scratchpad and
   fill it in order. Each row is a fact, the command that proves it, and
   the files that cite it. Leave no row blank: write `n/a` with the
   reason (Docker not running, remote endpoint).
2. Run the executable section: build the binary, build the Dockerfile,
   validate every YAML snippet, reproduce every console sample shown in
   the docs or on the landing, diff the output word for word.
3. Grep the risky phrases listed in the template across README.md,
   docs/*.md, AGENTS.md and the landing text, and check each hit against
   the code.
4. Dispatch one read-only subagent with the prompt at the end of the
   template (medium effort), then verify each of its findings yourself
   against the code before acting. Subagent findings carry no authority.
5. Fix, then re-run only the rows you touched. Record the filled
   template in the PR description or the release notes draft.

## Quick reference: drift-prone facts and their source of truth

| Fact | Source of truth |
|---|---|
| Go version | `go.mod` line `go`, must match `Dockerfile` ARG and CI `go-version` |
| Latest release | `gh release view --json tagName` |
| Required Hurl and k6 versions | `hurlgen.MinVersion`, `k6gen.MinVersion` |
| Version strings in examples | the latest tag, nothing older |
| Action majors (`checkout@v7`) | `.github/workflows/*.yml` pinned versions |
| CLI flags, defaults, arg counts | `--help` of each subcommand |
| What generated tests assert | `examples/generated/**` after `make hurl perf` |
| Lint output samples | a real run on a copy of the example with the typo applied |
| Rendered page dependencies | `grep -rn 'cdn\|<script' internal/renderer/templates` |
| Theme count and names | `view --list-themes` |
| Issue numbers cited as open | `gh issue view N --json state` |
| State table in AGENTS.md | `docs/ROADMAP.md` done list and the latest tag |

## Common mistakes

- Updating only the file the release touched. AGENTS.md said v0.5.0
  after v0.6.0 shipped and README kept 0.4.0 examples.
- Checking that a snippet parses, not that it runs. The pre-commit
  recipe was valid YAML for pre-commit's old format and failed on load.
- Describing the generator's intent, not its output. The docs once
  said Hurl files only carried criteria as comments after the generator
  had started emitting `[Asserts]`: read `examples/generated/` instead.
- Showing a console sample that the real command would not print.
- Treating "Docker is not running" as a pass. Write `n/a`, say so in the
  report, and run it before tagging.
