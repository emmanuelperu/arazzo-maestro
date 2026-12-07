---
name: releasing
description: Use when cutting an arazzo-maestro release (vX.Y.Z tag), when asked to publish a version, or when release notes, the landing banner or the docs stamps need fixing after a release
---

# Releasing arazzo-maestro

## Overview

A release is one annotated `vX.Y.Z` tag pushed on `origin/main` HEAD.
`.github/workflows/release.yml` runs goreleaser on the tag: binaries,
checksums, cosign signatures, SBOM, container image, GitHub release with
a changelog grouped from commit prefixes. No file is the source of
truth for the version: goreleaser injects it at build time, and the
version strings in README, docs and AGENTS.md are stamped afterwards
(step 8).

Pushing a tag is outward-facing and cannot be cleanly undone: the
maintainer confirms the version number before the push.

## Procedure

1. **Update main.** `git switch main && git pull --ff-only`.
2. **Check docs and run the gate.** Run the
   `checking-docs-before-release` skill, then the full gate of
   `.agents/rules/testing.md` (V1, V2). Fix what they find through
   normal PRs first. The latest CI run on `main` must be green:
   `gh run list --branch main --limit 3`.
3. **Pick the version.** Read the commits since the last tag
   (`git log $(git describe --tags --abbrev=0)..origin/main --oneline`).
   A `feat:` commit means a minor bump while the major is 0; only `fix:`
   commits mean a patch. Propose it, wait for the maintainer's go.
4. **Tag and push.**
   ```sh
   git tag -a vX.Y.Z -m "vX.Y.Z" origin/main
   git push origin vX.Y.Z
   ```
5. **Watch the run.** `gh run watch` on the `release` workflow. Then
   `gh release view vX.Y.Z` lists the assets.
6. **Edit the notes when needed.** The changelog groups (see
   `.goreleaser.yaml`) are Features (`feat:`), Bug fixes (`fix:`),
   CI / Build (`ci:`, `build:`, `make:`), Documentation (`docs:`) and
   Other, oldest first within a group; `chore:` commits are excluded,
   so mention them by hand when they matter. Add an "Upgrade notes"
   section when behaviour got stricter or a default
   changed. The landing banner takes the first Features bullet (else the
   first Bug fixes bullet) as its headline: put the most important
   feature first. Edit with `gh release edit vX.Y.Z --notes-file ...`.
7. **Redeploy the landing after a notes edit.** The release job
   dispatches `pages.yml` itself (a release made with `GITHUB_TOKEN`
   raises no `release` event). That run starts before any later notes
   edit, so after editing run `gh workflow run pages.yml --ref main`.
8. **Stamp the repo.** `make landing-check`; when it fails, run
   `make landing-sync` and open a docs PR with the result (version
   strings, Go minor, dependency count in README, docs, AGENTS.md and
   the landing page).

## Verify the published artifacts

The `.sig` assets are cosign bundles: verify with `--bundle`, not
`--signature`. The exact command is in the release notes footer
(`.goreleaser.yaml` `release.footer`).

## Common mistakes

- Tagging a local `main` that is behind `origin/main`: tag `origin/main`
  explicitly.
- Editing the notes and forgetting step 7: the landing keeps the old
  banner.
- A `test (macos-latest)` job queued without a runner fails after 15
  minutes with no step started: `gh run rerun <id> --failed`, it is not
  a code failure.
