package parser

import (
	"fmt"
	"strings"
	"testing"
)

// nestedSequence returns n nested flow sequences, the innermost empty:
// the outermost one is at depth 1 and the innermost at depth n.
func nestedSequence(n int) string {
	return strings.Repeat("[", n) + strings.Repeat("]", n)
}

func TestDecodeYAMLBoundsNestingDepth(t *testing.T) {
	// Two comment lines put the nesting on line 3.
	const prefix = "# deep\n# nesting\n"
	if _, err := DecodeYAML([]byte(prefix + nestedSequence(128))); err != nil {
		t.Errorf("128 levels: err = %v, want nil", err)
	}
	_, err := DecodeYAML([]byte(prefix + nestedSequence(129)))
	if err == nil {
		t.Fatal("129 levels: err = nil, want a depth error")
	}
	if msg := err.Error(); !strings.Contains(msg, "depth") || !strings.Contains(msg, "line 3") {
		t.Errorf("129 levels: err = %q, want it to mention the depth and line 3", msg)
	}
}

func TestParseBytesRejectsDeepNestingInPayload(t *testing.T) {
	src := "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nworkflows:\n  - workflowId: w\n    steps:\n      - stepId: a\n        operationId: op\n        requestBody:\n          payload: " + nestedSequence(200) + "\n"
	_, err := ParseBytes([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "depth") || !strings.Contains(err.Error(), "line 9") {
		t.Errorf("err = %v, want a depth error naming line 9", err)
	}
}

func TestDecodeYAMLBoundsNestingDepthAfterAliasExpansion(t *testing.T) {
	// Neither item is deeper than 101 levels as written; the alias puts
	// 100 levels under 30 more, 131 once expanded.
	src := "- &deep " + nestedSequence(100) + "\n- " + strings.Repeat("[", 30) + "*deep" + strings.Repeat("]", 30) + "\n"
	if _, err := DecodeYAML([]byte("- " + nestedSequence(100) + "\n- " + nestedSequence(30) + "\n")); err != nil {
		t.Fatalf("same shape without alias: err = %v, want nil", err)
	}
	_, err := DecodeYAML([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "depth") {
		t.Errorf("err = %v, want a depth error", err)
	}
}

// inheritedParametersDoc declares params workflow-level parameters and
// steps steps that inherit all of them.
func inheritedParametersDoc(params, steps int) string {
	var b strings.Builder
	b.WriteString("arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nworkflows:\n  - workflowId: w\n    parameters:\n")
	for i := range params {
		fmt.Fprintf(&b, "      - {name: p%d, in: query, value: v}\n", i)
	}
	b.WriteString("    steps:\n")
	for i := range steps {
		fmt.Fprintf(&b, "      - {stepId: s%d, operationId: op}\n", i)
	}
	return b.String()
}

func TestParseBytesBoundsInheritedParameterCopies(t *testing.T) {
	t.Run("2 parameters x 3 steps inherit", func(t *testing.T) {
		doc := mustParse(t, inheritedParametersDoc(2, 3))
		for _, s := range doc.Workflows[0].Steps {
			if len(s.Parameters) != 2 || !s.Parameters[0].Inherited || !s.Parameters[1].Inherited {
				t.Errorf("step %s parameters = %+v, want 2 inherited", s.StepID, s.Parameters)
			}
		}
	})
	t.Run("exactly 100,000 copies inherit", func(t *testing.T) {
		doc := mustParse(t, inheritedParametersDoc(250, 400))
		if got := len(doc.Workflows[0].Steps[399].Parameters); got != 250 {
			t.Errorf("last step has %d parameters, want 250", got)
		}
	})
	t.Run("more than 100,000 copies fail", func(t *testing.T) {
		doc, err := ParseBytes([]byte(inheritedParametersDoc(317, 317)))
		if err == nil {
			t.Fatalf("err = nil, want an error (doc has %d steps)", len(doc.Workflows[0].Steps))
		}
		if !strings.Contains(err.Error(), "parameter") {
			t.Errorf("err = %q, want it to mention the parameters", err)
		}
	})
}
