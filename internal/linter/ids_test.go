package linter

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// idDocument is a document that lints clean through the three passes,
// with its workflowId and stepId spliced in as YAML double-quoted
// scalars (Go escapes are valid YAML escapes).
func idDocument(workflowID, stepID string) string {
	return fmt.Sprintf(`
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: %s
    steps:
      - stepId: %s
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`, strconv.Quote(workflowID), strconv.Quote(stepID))
}

// lintIDs lints idDocument through LintFile and checks the parser kept
// both ids verbatim, so a red test never comes from a YAML quirk.
func lintIDs(t *testing.T, workflowID, stepID string) []Issue {
	t.Helper()
	src := idDocument(workflowID, stepID)
	doc := mustParse(t, src)
	if got := doc.Workflows[0].WorkflowID; got != workflowID {
		t.Fatalf("fixture: workflowId parsed as %q, want %q", got, workflowID)
	}
	if got := doc.Workflows[0].Steps[0].StepID; got != stepID {
		t.Fatalf("fixture: stepId parsed as %q, want %q", got, stepID)
	}
	path, _ := setupArazzoProject(t, src, tinyOpenAPI)
	issues, err := LintFile(t.Context(), path, oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatalf("LintFile: %v", err)
	}
	return issues
}

func TestLintAcceptsConformingIDs(t *testing.T) {
	for _, id := range []string{"wf", "get-product", "step_1", "A9-b_C"} {
		t.Run(id, func(t *testing.T) {
			for _, issue := range lintIDs(t, id, id) {
				t.Errorf("unexpected finding on conforming id %q: %s", id, issue)
			}
		})
	}
}

// controlCharacterIDs covers C0, DEL and C1 (unicode.IsControl): every
// one of them can break a line or a terminal in a generated file or in
// the lint output.
var controlCharacterIDs = []struct {
	name, id string
}{
	{"line feed", "list-catalog\nDELETE http://evil.example/all"},
	{"carriage return", "step\rforged"},
	{"tab", "step\tone"},
	{"nul", "step\x00one"},
	{"escape", "step\x1b[31mred"},
	{"unit separator", "step\x1f"},
	{"delete", "step\x7f"},
	{"C1 next line", "step\u0085forged"},
	{"C1 CSI", "step\u009b31m"},
	{"control only", "\n"},
}

func TestLintRejectsControlCharactersInStepID(t *testing.T) {
	for _, c := range controlCharacterIDs {
		t.Run(c.name, func(t *testing.T) {
			issues := lintIDs(t, "wf", c.id)
			if len(issues) != 1 {
				t.Fatalf("want exactly one finding for stepId %q, got %d: %v", c.id, len(issues), issues)
			}
			issue := issues[0]
			if issue.Severity != SeverityError {
				t.Errorf("want an error for stepId %q, got %s", c.id, issue)
			}
			if !strings.HasPrefix(issue.Path, "workflows[wf].steps[") {
				t.Errorf("finding path should name the step under workflows[wf].steps[...], got %q", issue.Path)
			}
			if !strings.Contains(issue.Path+" "+issue.Message, "stepId") {
				t.Errorf("finding should name the stepId field, got %s", issue)
			}
		})
	}
}

func TestLintRejectsControlCharactersInWorkflowID(t *testing.T) {
	for _, c := range controlCharacterIDs {
		t.Run(c.name, func(t *testing.T) {
			issues := lintIDs(t, c.id, "a")
			if len(issues) != 1 {
				t.Fatalf("want exactly one finding for workflowId %q, got %d: %v", c.id, len(issues), issues)
			}
			issue := issues[0]
			if issue.Severity != SeverityError {
				t.Errorf("want an error for workflowId %q, got %s", c.id, issue)
			}
			if !strings.HasPrefix(issue.Path, "workflows[") || strings.Contains(issue.Path, ".steps[") {
				t.Errorf("finding path should name the workflow, not a step, got %q", issue.Path)
			}
			if !strings.Contains(issue.Path+" "+issue.Message, "workflowId") {
				t.Errorf("finding should name the workflowId field, got %s", issue)
			}
		})
	}
}

// nonConformingIDs hold no control character but fall outside the
// [A-Za-z0-9_-]+ pattern the spec recommends (a SHOULD).
var nonConformingIDs = []struct {
	name, id string
}{
	{"dot", "step.1"},
	{"non-ASCII", "étape"},
	{"space", "a b"},
	{"slash", "x/y"},
	{"dot-dot", ".."},
	{"backtick", "a`b"},
	{"hash", "a#b"},
	{"quote", `a"b`},
	{"template", "{{x}}"},
	{"line separator", "a b"},
}

func TestLintWarnsOnStepIDOutsideRecommendedPattern(t *testing.T) {
	for _, c := range nonConformingIDs {
		t.Run(c.name, func(t *testing.T) {
			issues := lintIDs(t, "wf", c.id)
			if len(issues) != 1 {
				t.Fatalf("want exactly one finding for stepId %q, got %d: %v", c.id, len(issues), issues)
			}
			issue := issues[0]
			if issue.Severity != SeverityWarning {
				t.Errorf("want a warning, not an error, for stepId %q, got %s", c.id, issue)
			}
			if !strings.HasPrefix(issue.Path, "workflows[wf].steps[") {
				t.Errorf("finding path should name the step under workflows[wf].steps[...], got %q", issue.Path)
			}
			if !strings.Contains(issue.Path+" "+issue.Message, "stepId") {
				t.Errorf("finding should name the stepId field, got %s", issue)
			}
		})
	}
}

func TestLintWarnsOnWorkflowIDOutsideRecommendedPattern(t *testing.T) {
	for _, c := range nonConformingIDs {
		t.Run(c.name, func(t *testing.T) {
			issues := lintIDs(t, c.id, "a")
			if len(issues) != 1 {
				t.Fatalf("want exactly one finding for workflowId %q, got %d: %v", c.id, len(issues), issues)
			}
			issue := issues[0]
			if issue.Severity != SeverityWarning {
				t.Errorf("want a warning, not an error, for workflowId %q, got %s", c.id, issue)
			}
			if !strings.HasPrefix(issue.Path, "workflows[") || strings.Contains(issue.Path, ".steps[") {
				t.Errorf("finding path should name the workflow, not a step, got %q", issue.Path)
			}
			if !strings.Contains(issue.Path+" "+issue.Message, "workflowId") {
				t.Errorf("finding should name the workflowId field, got %s", issue)
			}
		})
	}
}

// The committed examples conform: the id checks add no finding to them.
// order-events keeps its two AsyncAPI warnings and nothing else.
func TestLintAddsNoFindingToTheExamples(t *testing.T) {
	examples, err := filepath.Glob(filepath.Join("..", "..", "examples", "*.arazzo.yaml"))
	if err != nil || len(examples) == 0 {
		t.Fatalf("no example found: %v", err)
	}
	for _, path := range examples {
		t.Run(filepath.Base(path), func(t *testing.T) {
			issues, err := LintFile(t.Context(), path, oasresolver.DefaultRemoteOptions())
			if err != nil {
				t.Fatalf("LintFile: %v", err)
			}
			for _, issue := range issues {
				if issue.Severity == SeverityWarning && strings.Contains(issue.Message, "lint does not resolve AsyncAPI documents") {
					continue
				}
				t.Errorf("unexpected finding: %s", issue)
			}
		})
	}
}
