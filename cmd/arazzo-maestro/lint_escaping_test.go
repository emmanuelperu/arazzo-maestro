package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const escapingOpenAPI = `
openapi: "3.1.0"
info: { title: Tiny, version: "1.0.0" }
paths:
  /ping:
    get:
      operationId: ping
      responses: { "200": { description: ok } }
`

// errorCountPattern reads the error count from the error lint returns:
// "N error(s) and M warning(s) found" or "N issue(s) found".
var errorCountPattern = regexp.MustCompile(`^(\d+) (?:error|issue)\(s\)`)

// assertFindingLinesOnly checks every line of a lint output is a finding
// line, a tab-indented continuation of one or the OK line, that the
// hostile value is printed in its escaped form, and that lint counts as
// many errors as the output shows [error] lines.
func assertFindingLinesOnly(t *testing.T, output string, lintErr error, escaped string) {
	t.Helper()
	if !strings.Contains(output, "[error]") || !strings.Contains(output, escaped) {
		t.Errorf("output should carry an [error] finding with the escaped value %q, got %q", escaped, output)
	}
	errorLines := 0
	for line := range strings.SplitSeq(strings.TrimSuffix(output, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "[error] "):
			errorLines++
		case strings.HasPrefix(line, "[warning] "), strings.HasPrefix(line, "\t"), strings.HasPrefix(line, "OK: "):
		default:
			t.Errorf("a document value forged an output line: %q", line)
		}
		if strings.HasPrefix(line, "DELETE") || strings.HasPrefix(line, "[error] forged") {
			t.Errorf("a document value forged an output line: %q", line)
		}
	}
	if lintErr == nil {
		return
	}
	m := errorCountPattern.FindStringSubmatch(lintErr.Error())
	if m == nil {
		t.Errorf("cannot read the error count from %q", lintErr)
		return
	}
	if want, _ := strconv.Atoi(m[1]); errorLines != want {
		t.Errorf("lint counts %d error(s) but prints %d [error] line(s): a document value forged a finding line\n%s", want, errorLines, output)
	}
}

// A source url cannot hold a raw control character (net/url rejects it),
// but a percent-encoded one survives and is decoded into the resolved
// file path the finding prints.
func TestLintEscapesDocumentValuesInFindings(t *testing.T) {
	cases := []struct {
		name   string
		arazzo string
		// escaped is how the hostile value must read in the output.
		escaped string
		setup   func(t *testing.T, dir string)
	}{
		{
			name: "hostile source type reported by an action finding",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: "openapi\n[error] forged: line"
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: $sourceDescriptions.api.ping
        action: send
`,
			escaped: `openapi\n[error] forged: line`,
		},
		{
			name: "workflow dependsOn cycle through a hostile workflowId",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: "a\nDELETE http://evil.example/all"
    dependsOn: [b]
    steps:
      - stepId: s
        operationId: ping
  - workflowId: b
    dependsOn: ["a\nDELETE http://evil.example/all"]
    steps:
      - stepId: s
        operationId: ping
`,
			escaped: `a\nDELETE http://evil.example/all -> b -> a\nDELETE http://evil.example/all`,
		},
		{
			name: "step dependsOn cycle through a hostile stepId",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: "s\nDELETE http://evil.example/all"
        operationId: ping
        dependsOn: [t]
      - stepId: t
        operationId: ping
        dependsOn: ["s\nDELETE http://evil.example/all"]
`,
			escaped: `$workflows.wf.steps.s\nDELETE http://evil.example/all -> $workflows.wf.steps.t`,
		},
		{
			name: "unqualified hostile operationId with several sources",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: other
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s
        operationId: "ping\nDELETE http://evil.example/all"
`,
			escaped: `use $sourceDescriptions.<name>.ping\nDELETE http://evil.example/all to disambiguate`,
		},
		{
			name: "source file not found at a path holding a newline",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: "missing.yaml%0ADELETE evil.example/all"
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s
        operationId: ping
`,
			escaped: `missing.yaml\nDELETE evil.example/all`,
		},
		{
			name: "source that cannot load at a path holding a newline",
			arazzo: `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: "dir%0ADELETE evil.example/all"
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: s
        operationId: ping
`,
			escaped: `dir\nDELETE evil.example/all: oasresolver: `,
			setup: func(t *testing.T, dir string) {
				if err := os.MkdirAll(filepath.Join(dir, "dir\nDELETE evil.example", "all"), 0o700); err != nil {
					t.Skipf("the file system refuses a newline in a directory name: %v", err)
				}
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(escapingOpenAPI), 0o600); err != nil {
				t.Fatal(err)
			}
			if c.setup != nil {
				c.setup(t, dir)
			}
			path := filepath.Join(dir, "doc.arazzo.yaml")
			if err := os.WriteFile(path, []byte(c.arazzo), 0o600); err != nil {
				t.Fatal(err)
			}
			stdout, _, err := runCmd(t, "lint", path)
			if err == nil {
				t.Errorf("want a non-nil error (exit code 1), stdout:\n%s", stdout)
			}
			assertFindingLinesOnly(t, stdout, err, c.escaped)
		})
	}
}

// twoMissingRefsOpenAPI makes libopenapi report one line per missing
// $ref in a single error.
const twoMissingRefsOpenAPI = `
openapi: 3.1.0
info: {title: x}
paths:
  /a:
    get:
      parameters:
        - $ref: "#/nope"
        - $ref: "#/nope2"
`

func TestLintPrintsEachLineOfAMultiLineSourceErrorAsAContinuation(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(twoMissingRefsOpenAPI), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "doc.arazzo.yaml")
	const doc = `
arazzo: 1.0.1
info: { title: t, version: "1" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: ping
`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmd(t, "lint", path)
	if err == nil {
		t.Errorf("want a non-nil error (exit code 1), stdout:\n%s", stdout)
	}
	assertFindingLinesOnly(t, stdout, err, "cannot load ")
	for _, want := range []string{
		"component `#/nope` does not exist in the specification",
		"component `#/nope2` does not exist in the specification",
	} {
		onContinuation := false
		for line := range strings.SplitSeq(stdout, "\n") {
			if strings.HasPrefix(line, "\t") && strings.Contains(line, want) && !strings.Contains(line, `\n`) {
				onContinuation = true
			}
		}
		if !onContinuation {
			t.Errorf("%q should sit alone on a tab-indented continuation line, got:\n%s", want, stdout)
		}
	}
	if strings.Contains(stdout, `\ncomponent`) {
		t.Errorf("the loader error lines should not be collapsed into a literal \\n, got:\n%s", stdout)
	}
}
