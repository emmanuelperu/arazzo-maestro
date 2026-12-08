# Release docs check: <tag> on <date>

Copy to a scratch directory outside the repo (called `$S` below), fill
every row. The `sed -i ''` commands are BSD/macOS syntax; use `sed -i`
with GNU sed. Status: OK, FIX (with the file),
or n/a (with the reason). Run from the repo root.

## 1. Facts

| Fact | Command | Value | Cited in | Status |
|---|---|---|---|---|
| Go version | `grep '^go ' go.mod; grep 'ARG GO_VERSION' Dockerfile; grep -rn 'go-version' .github/workflows docs/RECIPES.md docs/index.html` | | AGENTS.md, README.md, RECIPES.md, landing, Dockerfile | |
| Latest tag | `gh release view --json tagName,publishedAt -q '.tagName+" "+.publishedAt'` | | AGENTS.md state table, README badges | |
| Release-bound facts stamped | `make landing-check` (version strings, landing banner, Go minor, dependency count in docs/index.html, README.md, docs/RECIPES.md, AGENTS.md); run `make landing-sync` and commit when it fails. The Pages deploy runs the same script on every release, so the live page may be ahead of the committed file. | | landing, README, RECIPES, AGENTS.md | |
| Older version strings | `grep -rnE '\b0\.[0-9]+\.[0-9]+\b' README.md docs/*.md AGENTS.md docs/index.html \| grep -v CHANGELOG` | | every hit must be the latest tag or a dated history line | |
| Action majors | `grep -rhoE 'actions/[a-z-]+@v[0-9]+' .github/workflows docs README.md \| sort \| uniq -c` | | RECIPES.md, landing CI snippet | |
| Binary size | `go build -ldflags '-s -w' -o /tmp/am ./cmd/arazzo-maestro && du -h /tmp/am` (or release asset sizes) | | README, landing pillars | |
| Dependencies | `go list -m -json all \| jq -r 'select(.Indirect!=true and .Main!=true).Path'` | | AGENTS.md Stack, README, landing specs | |
| Themes | `go run ./cmd/arazzo-maestro view --list-themes` | | README Themes, AGENTS.md | |
| CLI flags and defaults | `for c in lint view 'test gen e2e' 'test gen perf' 'test run e2e'; do go run ./cmd/arazzo-maestro $c --help; done` | | docs/CLI.md (primary reference), README Built-in CLI, TEST_GENERATION, landing commands | |
| Arg count of lint | `grep -n 'Args:' cmd/arazzo-maestro/*.go` (MinimumNArgs(1) since #116) | | pre-commit recipe (passes the staged files), `make lint` (one call) | |
| Rendered page deps | `grep -rn 'cdn\|<script\|https://' internal/renderer/templates` | | "offline", "standalone", "no JavaScript" claims | |
| Hurl asserts | `make hurl && grep -A2 '\[Asserts\]' examples/generated/e2e/hurl/shop/happy-path-checkout.hurl \| head` | | "criteria become asserts" claims | |
| k6 checks | `make perf && grep -c 'check(' examples/generated/perf/k6/shop/happy-path-checkout.k6.js` | | TEST_GENERATION, landing perf band | |
| Inputs of the shop example | `sed -n '/^# Inputs/,/^$/p' examples/generated/e2e/hurl/shop/happy-path-checkout.hurl` | | every `test run e2e` command shown must pass them with `--variable` | |
| Issues cited as open or planned | `grep -rhoE '#[0-9]+' README.md docs/ROADMAP.md docs/SPEC_COMPLIANCE.md AGENTS.md \| sort -u` then `gh issue view N --json state -q .state` for those marked open/planned | | ROADMAP, SPEC_COMPLIANCE | |
| AGENTS.md state table | compare each row with docs/ROADMAP.md done list and the repo (screenshots exist? landing exists?) | | AGENTS.md | |
| make targets and paths | `make help`; `make dist && find dist -maxdepth 3 -type d` | | AGENTS.md Useful commands | |

## 2. Executable snippets

| Snippet | Command | Status |
|---|---|---|
| Dockerfile builds with the go.mod version | `docker build --build-arg VERSION=<tag> -t arazzo-maestro:check . && docker run --rm -v "$PWD/examples":/work -w /work arazzo-maestro:check lint shop.arazzo.yaml` | |
| CI recipe parses and names real actions | extract the YAML block of RECIPES.md to `$S/arazzo.yml`, then `ruby -ryaml -e 'd=YAML.load_file(ARGV[0]); p d.keys; p d["jobs"].keys' $S/arazzo.yml` | |
| Pre-commit recipe loads | extract the block to `$S/.pre-commit-config.yaml`, then `(cd $S && git init -q . && pre-commit validate-config)` | |
| Pre-commit hook with two staged files | in `$S`: two matching files staged, `pre-commit run --all-files`; must not fail on arg count | |
| Lint demo reproduces | copy `examples/shop.arazzo.yaml` and `shop-openapi.yaml` to `$S`, apply the three renames shown (`sed -i '' -e '42s/list-catalog/catalog/' -e '116s/transactionId:/txId:/' -e '157s/pay-refused/retry-payment/'`), run `bin/arazzo-maestro lint`: the three errors, their order and the line numbers 66, 120, 185 must match docs/index.html; then fix the references (`-e '66s/list-catalog/catalog/' -e '120s/outputs.transactionId/outputs.txId/' -e '185s/pay-refused/retry-payment/'`) and expect `OK`. README.md keeps its own sample (version pattern + createOrder). | |
| Rule cards on the landing | every message quoted in the `.rules` cards must come out of the binary: write one scratch file per card (unknown field, forward `$steps` reference, unknown `goto` target, wrong method in `operationPath`) and diff the messages; `warnings do not` fail: a `stepId` on a `type: end` action must print `[warning]` and exit 0 | |
| Every `$ arazzo-maestro ...` line in README, docs and landing | run it (or `--help` when it needs a live endpoint), flags must exist | |
| Documentation site builds | `make site` (needs Node, and `npm ci` downloads packages); catches broken frontmatter and links before the Pages deploy. `n/a` when Node is absent, run it before tagging | |
| Full local gate | see `.agents/rules/testing.md` V1, then `git status --short examples/generated` (must be empty) | |

## 3. Risky phrases to grep

```
grep -rniE 'offline|standalone|no javascript|zero (js|requests)|become(s)? (asserts|checks)|exits? 1|first broken|latest v|pending|coming soon|planned|out of scope|~[0-9]+ ?MB|[0-9]+ dependencies' README.md docs/*.md AGENTS.md
perl -0pe 's/<style>.*?<\/style>//s; s/<[^>]+>//g' docs/index.html | grep -niE 'offline|standalone|no javascript|assert|exits? 1|coming soon|install'
```

For each hit: quote the sentence, name the proof (row above or a
command), mark OK or FIX.

## 4. Second opinion (subagent prompt)

Dispatch read-only, medium effort, then verify every finding yourself.

```
Read-only review of arazzo-maestro documentation accuracy. Compare README.md, AGENTS.md, docs/GETTING_STARTED.md, docs/CLI.md, docs/ROADMAP.md, docs/SPEC_COMPLIANCE.md, docs/TEST_GENERATION.md, docs/RECIPES.md and the text of docs/index.html against the code: cmd/, internal/, Makefile, Dockerfile, .github/workflows, go.mod, examples/generated. For every claim that names a version, a number, a flag, a path, a command output, an issue number or a behaviour, find the source in the code and say whether it matches. Report only mismatches, each as: file:line, the claim, what the code does, severity (high = a copied snippet fails, medium = a false statement, low = stale wording). Then list what you checked and found correct. Do not edit files.
```

## 5. Result

- Rows marked FIX: <count>, fixed in <commit or PR>
- Rows marked n/a: <list with reasons>
- Subagent findings confirmed / rejected: <counts>
