package linter

import (
	"fmt"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// nonFiniteDoc is a valid document whose placeholders take a value each:
// a finite number keeps it clean, a YAML non-finite number must not.
const nonFiniteDoc = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: pong
        x-weird: %s
        parameters:
          - name: limit
            in: query
            value: %s
        requestBody:
          contentType: application/json
          payload:
            amount: %s
        successCriteria:
          - condition: $statusCode == 200
        onFailure:
          - name: poll
            type: retry
            stepId: a
            retryAfter: %s
            retryLimit: 2
`

// nonFiniteYAML lists the spellings YAML 1.2 resolves to a non-finite float.
var nonFiniteYAML = []string{".inf", ".Inf", ".INF", "+.inf", "+.Inf", "-.inf", "-.Inf", "-.INF", ".nan", ".NaN", ".NAN"}

// lintFileNoPanic runs LintFile and turns a panic into a test error, so
// one crashing case does not abort the rest of the package.
func lintFileNoPanic(t *testing.T, path string) (issues []Issue, panicked bool) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("LintFile panicked: %v", r)
			panicked = true
		}
	}()
	issues, err := LintFile(t.Context(), path, oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatalf("LintFile: %v", err)
	}
	return issues, false
}

func TestLintFileReportsNonFiniteNumbersWithoutPanicking(t *testing.T) {
	t.Run("finite values lint clean", func(t *testing.T) {
		path, _ := setupArazzoProject(t, fmt.Sprintf(nonFiniteDoc, "1", "1", "1", "1"), tinyOpenAPI)
		issues, _ := lintFileNoPanic(t, path)
		for _, issue := range issues {
			t.Errorf("unexpected finding: %s", issue)
		}
	})
	locations := []struct {
		name     string
		pathPart string
		place    func(v string) []any
	}{
		{"retryAfter", "retryAfter", func(v string) []any { return []any{"1", "1", "1", v} }},
		{"payload literal", "payload", func(v string) []any { return []any{"1", "1", v, "1"} }},
		{"x- extension", "x-weird", func(v string) []any { return []any{v, "1", "1", "1"} }},
		{"parameter value", "parameters", func(v string) []any { return []any{"1", v, "1", "1"} }},
	}
	for _, loc := range locations {
		for _, v := range nonFiniteYAML {
			t.Run(loc.name+" "+v, func(t *testing.T) {
				path, _ := setupArazzoProject(t, fmt.Sprintf(nonFiniteDoc, loc.place(v)...), tinyOpenAPI)
				issues, panicked := lintFileNoPanic(t, path)
				if panicked {
					return
				}
				for _, issue := range issues {
					if issue.Severity == SeverityError && strings.Contains(issue.Path, loc.pathPart) {
						return
					}
				}
				t.Errorf("want an error finding whose path contains %q, got %v", loc.pathPart, issues)
			})
		}
	}
}
