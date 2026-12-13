---
name: resolving-issues
description: Use when asked to resolve, fix or implement a GitHub issue of arazzo-maestro end to end (e.g. "/resolving-issues 170"), from tests first to a draft pull request
---

# Resolving an issue end to end

## Overview

The main session orchestrates; five subagents do the work. Run this skill in the main session, not inside a subagent: the maintainer sees every step and can answer the questions of steps 1 and 6.

| Step | Who | Writes code |
|---|---|---|
| Frame the issue | orchestrator | no |
| Tests first | `issue-test-writer` | tests only |
| Implement | `go-implementer` | production code |
| Review | `go-quality-reviewer` + `relevance-reviewer`, in parallel | no |
| Docs consistency | `docs-consistency-reviewer` | no |
| Final gate, commit, draft PR | orchestrator | no |

The orchestrator never trusts a report: it reruns the tests and the gate itself before claiming anything.

Input: one issue number, `$ARGUMENTS`. One issue per run; ask for the number when it is missing.

All subagents share one manual worktree (step 2) instead of `isolation: worktree`: that option gives each subagent its own copy, and the implementer must see the tests the test writer left.

## 1. Frame the issue

1. `gh issue view <n> --comments`. Read `AGENTS.md` and the `.agents/rules/` files the issue touches.
2. Stop and ask the maintainer when the issue is a tracking issue, spans several independent changes, needs a product decision, or is already fixed on `origin/main` (spec-fidelity S5: reproduce first).
3. Write 3 to 7 acceptance criteria, each observable by a test (output, error, exit code), and the list of packages involved. Show them to the maintainer before going on when the issue leaves room for interpretation.
4. When the issue is about Arazzo behaviour, read the relevant sections of the [Arazzo specification](https://spec.openapis.org/arazzo/latest.html) (the version the affected documents declare) and quote them verbatim in every subagent brief. Subagents do not fetch the spec themselves: rule S1 forbids recalling it, so the orchestrator reads it once for all of them.
5. When the issue changes no Go behaviour (docs, CSS, CI, chore), skip step 3: there is nothing for a test to prove, and a made-up test is worse than none. Steps 4 to 9 still apply.

## 2. Isolate

```sh
git fetch origin
git worktree add .claude/worktrees/issue-<n> -b <type>/<n>-<slug> origin/main
```

`<type>` is `fix`, `feat`, `test`, `docs` or `chore`; the branch name is English. In the worktree, check `git branch --show-current` and that `git config user.email` is the identity the maintainer uses for this repository.

Every subagent brief starts with the absolute worktree path and the instruction to run every command from it.

## 3. Tests first

Start `issue-test-writer` with: worktree path, issue number and title, acceptance criteria, packages involved. Give no implementation idea.

Then rerun the command it reports. The new tests must fail on assertions that match the issue, and the rest of `go test ./...` must still pass. If not, send it back once with what is wrong.

## 4. Implement

Start `go-implementer` with: worktree path, issue number, acceptance criteria, the test names and their command. Then rerun `go test -race ./...` yourself: everything must pass, and `git diff -- '*_test.go'` must be empty, which proves the tests written in step 3 were not touched. For that, stage only the test files right after step 3, with `git add -- '*_test.go'`; a production stub the test writer added stays unstaged, since the implementer is meant to replace it.

If the implementer says a test is wrong, decide with evidence: fix the test through `issue-test-writer`, or send the implementer back.

## 5. Review in parallel

Nothing is committed before step 9, so the reviewers read the working tree against the base. First run `git add -N .` in the worktree so new untracked files show up in `git diff origin/main`.

Start both reviewers in one message:

- `go-quality-reviewer`: worktree path, base `origin/main`.
- `relevance-reviewer`: worktree path, base `origin/main`, issue number, acceptance criteria, quoted spec sections. Not the implementer's report.

## 6. Fix loop

Check each `blocking` finding against the code before forwarding it; drop the ones that do not hold and say why. Send the rest to `go-implementer`, then rerun only the reviewer(s) that raised them.

At most 2 fix rounds. After that, stop and report the remaining findings to the maintainer with the state of the branch. `minor` findings are not fixed by default; they go in the PR description.

## 7. Docs consistency

Once the code no longer changes, run `git add -N .` again (the fix loop may have created files), then start `docs-consistency-reviewer` with: worktree path, base `origin/main`, issue number. Not the implementer's report. It runs after the fix loop because a fix can change a flag or a message the docs quote; for a docs-only issue it is the only reviewer whose verdict matters for the docs.

Check each `blocking` finding (rerun the command it cites), then send the ones that hold to `go-implementer`, who edits the docs. One round, then rerun `docs-consistency-reviewer` once to confirm; blocking findings it still reports go to the maintainer, `minor` ones to the PR description.

## 8. Final gate, run by the orchestrator

From the worktree, the gate of `.agents/rules/testing.md`:

- V1: `go test -race -cover ./...`, `make vet lint dist hurl perf agents`, `golangci-lint run`
- V2: `git status --short examples/generated` empty, or each change intended and explained
- V3 when `internal/hurlgen` or `internal/k6gen` changed
- V4 when the change adds a path no example reaches
- V6 when README, `docs/index.html`, `docs/RECIPES.md` or `AGENTS.md` changed

V5 (mock run, needs Docker) is offered to the maintainer, not run by default. Never call a non-local URL without the maintainer's approval.

A failing check sends the work back to step 6 (step 7 for a doc finding); it never leads to editing rules, lint config or CI to hide it.

## 9. Commit and draft PR

1. Check the branch again, in the same command as the commit.
2. One commit per intent. Subject in English, imperative, 70 characters at most, conventional prefix (`fix:`, `feat:`...). A body only when it adds what the diff cannot show, one paragraph per line, no hard wrap. No `Co-Authored-By` line, no AI attribution.
3. Respect any push restriction the maintainer has stated (time slots, release freeze). When one applies, stop after the local commit and say so.
4. Push and open a draft:
   ```sh
   git push -u origin HEAD
   gh pr create --draft --title "<subject>" --body-file <file>
   ```
   The body is in English: what changed and why, `Closes #<n>`, the spec section quoted when relevant (S1), the gate results, the intended `examples/generated/` changes, the `minor` findings left open. No AI attribution.

## Report to the maintainer

- The PR URL in full.
- Files changed, with the reason.
- Gate: which checks ran (V1 to V7) and their result.
- Review rounds: findings fixed, findings dropped and why, `minor` findings left.
- Anything noticed but not fixed.

## Red flags

| Thought | Reality |
|---|---|
| "The implementer said the gate passes" | Rerun it. Reports are claims, not evidence. |
| "This test is too strict, let the implementer relax it" | Tests change only through `issue-test-writer`, with a reason. |
| "A third fix round will get there" | Two rounds, then the maintainer decides. |
| "The reviewer is probably right" | Check the finding against the code before forwarding it. |
| "I'll fix that unrelated bug while I'm here" | Note it in the report; one PR, one issue. |
