package linter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

func lintSource(t *testing.T, src string) []Issue {
	t.Helper()
	path := filepath.Join(t.TempDir(), "doc.arazzo.yaml")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	issues, err := LintFile(t.Context(), path, oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	return issues
}

// Every document also breaks the schema, whose findings would quote the
// repeated text.
func TestLintReportsOnlyTheExpansionLimitOnSchemaErrors(t *testing.T) {
	text := strings.Repeat("a", 1<<20)
	const head = "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nsourceDescriptions: [{name: api, url: ./api.yaml, type: openapi}]\n"
	const workflow = "workflows:\n  - workflowId: big\n    steps:\n"
	var mergedSteps strings.Builder
	for i := range 80 {
		fmt.Fprintf(&mergedSteps, "      - {<<: *blob, stepId: s%d, operationId: createItem}\n", i)
	}
	mergedKey := "x-blob: &blob\n  ? " + text + "\n  : v\n" + workflow + mergedSteps.String()
	aliasText := []string{"aliases", "8388608"}
	for _, tt := range []struct {
		name, src string
		want      []string
	}{
		{"key merged into steps", head + mergedKey, aliasText},
		{"operationId sequence", head + "x-blob: &blob " + text + "\n" + workflow +
			"      - {stepId: s, operationId: [" + strings.TrimSuffix(strings.Repeat("*blob, ", 80), ", ") + "]}\n", aliasText},
		{"nesting limit met first", head + "x-deep: " + strings.Repeat("[", 130) + strings.Repeat("]", 130) + "\n" + mergedKey,
			[]string{"nesting depth", "128"}},
		{"node limit met first", head + "x-wide: [" + strings.Repeat("~,", 1_000_000) + "]\n" + mergedKey,
			[]string{"nodes", "1000000"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			issues := lintSource(t, tt.src)
			size := 0
			for _, issue := range issues {
				size += len(issue.Path) + len(issue.Message)
			}
			if size > 1024 {
				t.Errorf("findings hold %d bytes, want at most 1024", size)
			}
			if len(issues) != 1 {
				t.Fatalf("got %d findings, want 1; first: %.200q", len(issues), fmt.Sprint(issues))
			}
			msg := issues[0].Message
			if issues[0].Severity != SeverityError {
				t.Errorf("severity = %v, want an error", issues[0].Severity)
			}
			for _, want := range tt.want {
				if !strings.Contains(msg, want) {
					t.Errorf("finding = %.200q, want it to mention %q", msg, want)
				}
			}
		})
	}
}

func TestLintKeepsTheSchemaDiagnosisOnOtherParseErrors(t *testing.T) {
	issues := lintSource(t, "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nsourceDescriptions: [{name: api, url: ./api.yaml, type: openapi}]\nworkflows:\n  - workflowId: w\n    steps:\n      - operationId: createItem\n")
	if !hasErrorAt(issues, "workflows[0].steps[0]") {
		t.Errorf("want the schema finding on workflows[0].steps[0], got %.300q", fmt.Sprint(issues))
	}
	if containsMessage(issues, "step is missing required field") {
		t.Errorf("parser error reported next to the schema finding: %.300q", fmt.Sprint(issues))
	}
}
