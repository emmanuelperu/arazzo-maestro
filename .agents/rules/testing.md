# Verification before a change is done

> **Guiding principle**: a change is done when the three outputs (HTML
> pages, Hurl e2e tests, k6 perf tests) still regenerate, and the
> generated tests still run. Green unit tests alone do not prove that.

## Rules

### V1, Run the full local gate, on every example

Before pushing, run this gate, never a subset and never on a single
example. It covers what `.github/workflows/ci.yml` checks, plus the
regeneration CI does not do:

```sh
go test -race -cover ./...
make vet lint dist hurl perf agents
golangci-lint run          # same version as .github/workflows/ci.yml
```

The `lint`, `dist`, `hurl`, `perf` and `agents` targets glob every
`examples/*.arazzo.yaml`, so a new example is covered without changing
the command. CI also runs `govulncheck ./...` (it downloads the
vulnerability database) and a `ZgotmplZ` check on the rendered pages.

### V2, The generated tree must not move by accident

`examples/generated/` is checked in: it is the golden output of the
test generators. After `make hurl perf agents`:

```sh
git status --short examples/generated
```

must be empty. A diff means the generated tests changed: either it is
the point of the change (commit it in the same PR and say so in the PR
description) or it is a regression.

### V3, Generated files must parse in their own tool

A generator test that compares strings does not prove the output runs.
When a change touches `internal/hurlgen` or `internal/k6gen`, check the
regenerated files with the real tools:

```sh
fail=0
for f in examples/generated/e2e/hurl/*/*.hurl; do hurlfmt --check "$f" >/dev/null 2>&1; [ $? -eq 2 ] && { echo "$f"; fail=1; }; done
for f in examples/generated/perf/k6/*/*.k6.js; do k6 archive "$f" -O /tmp/k6-check.tar >/dev/null || { echo "$f"; fail=1; }; done
[ $fail -eq 0 ]
```

`hurlfmt --check` exits 3 on a file it would only reformat (the
committed files do too) and 2 on a parse error: only 2 is a failure.

### V4, Exercise new behaviour the examples do not cover

When a change adds a code path no committed example reaches, write a
scratch `.arazzo.yaml` outside the repo (copy an OpenAPI file from
`examples/` next to it), then drive the built binary on it: `lint`,
`view`, `view --format mermaid`, `view --format markdown`, `view --format mcp`, `test gen e2e`, `test gen perf`. Check
the outputs as in V3.

### V5, Run the generated tests against a mock when runtime behaviour changes

When a change alters what the generated tests send or check, run them
for real against the local Microcks mock, never against a public
endpoint:

```sh
./mocking/start-mock-server.sh    # needs Docker; prints the mock URLs and run commands
./mocking/stop-mock-server.sh
```

See [`mocking/README.md`](../../mocking/README.md). The script prints a
`test run e2e` command for shop, auth, checkout-branching and travel,
and one k6 command (shop): every e2e run must pass. For each other k6
script, pass the same mock URL and variables as its e2e command, as
`-e BASE_URL=...` or `-e BASE_URL_<source>=...` (the header of the
`.k6.js` file lists them): without them, a script falls back to the
OpenAPI `servers` URL, which is a public host. With
`--vus 1 --iterations 1`, each must report 100 % checks and 0 % failed
requests. `order-events` has AsyncAPI steps this mock does not serve.
A run that passed before the change and fails after it is a
regression, not a flaky mock.

### V6, Docs stay in step with the release

When a change touches `README.md`, `docs/index.html`,
`docs/RECIPES.md` or `AGENTS.md` (the files `scripts/landing-sync.sh`
stamps), run `make landing-check`: it fails when a release-bound fact
(version, Go minor, dependency count) lags behind the latest release or
`go.mod`. Fix with `make landing-sync`. It reads the latest release
with `gh release view`, so it needs `gh` and the GitHub API; the other
guides under `docs/` are covered by the `checking-docs-before-release`
skill.

### V7, A permissive server proves nothing

A 200 from a mock does not prove a request carried the right value:
Hurl 8 parses some placeholder filters and silently ignores them. When
a test depends on a substituted value, inspect the rendered request
(`hurl --verbose`) instead of trusting the status.

## Checklist

- [ ] V1: `go test -race -cover ./...`, `make vet lint dist hurl perf agents` and `golangci-lint run` clean
- [ ] V2: `git status --short examples/generated` empty, or the diff is intended and explained
- [ ] V3: generator change, every `.hurl` and `.k6.js` parses
- [ ] V4: new path covered by a scratch example
- [ ] V5: runtime change, mock run with zero regression
- [ ] V6: docs change, `make landing-check` clean
