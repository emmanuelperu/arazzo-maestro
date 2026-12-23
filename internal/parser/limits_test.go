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

// Every shape reaches exactly 8 MiB of text through aliases; the text at
// the anchors comes on top, so each accepted document holds more than that.
func TestDecodeYAMLBoundsTextRepeatedByAliases(t *testing.T) {
	const mib = 1 << 20
	text := strings.Repeat("a", mib)
	for _, tt := range []struct{ name, src string }{
		{"values", "- &s " + text + "\n" + strings.Repeat("- *s\n", 8)},
		{"non-ASCII text counts bytes", "- &s " + strings.Repeat("é", mib/2) + "\n" + strings.Repeat("- *s\n", 8)},
		{"keys of an aliased mapping", "- &m\n  ? " + text + "\n  : ''\n" + strings.Repeat("- *m\n", 8)},
		{"aliased keys", "- &s " + text + "\n" + strings.Repeat("- {*s : ''}\n", 8)},
		{"nested aliases", "- &s " + text + "\n- &pair [*s, *s]\n" + strings.Repeat("- *pair\n", 3)},
		{"merge keys", "- &m {k: " + text[1:] + "}\n" + strings.Repeat("- <<: *m\n", 8)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := DecodeYAML([]byte(tt.src)); err != nil {
				t.Errorf("8388608 repeated bytes: err = %.200q, want nil", err.Error())
			}
			_, err := DecodeYAML([]byte(tt.src + "- &one b\n- *one\n"))
			if err == nil {
				t.Fatal("8388609 repeated bytes: err = nil, want an alias text error")
			}
			if msg := err.Error(); !strings.Contains(msg, "aliases") || !strings.Contains(msg, "8388608") {
				t.Errorf("8388609 repeated bytes: err = %.200q, want it to mention aliases and 8388608", msg)
			}
		})
	}
}

func TestDecodeYAMLAcceptsLargeTextWithoutAliases(t *testing.T) {
	text := strings.Repeat("a", 9<<20)
	for name, src := range map[string]string{
		"plain":           "- " + text + "\n",
		"unused anchor":   "- &s " + text + "\n",
		"unrelated alias": "- " + text + "\n- &small b\n- *small\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodeYAML([]byte(src)); err != nil {
				t.Errorf("err = %.200q, want nil", err.Error())
			}
		})
	}
}

func TestParseBytesAcceptsOrdinaryPayloadReuse(t *testing.T) {
	var b strings.Builder
	b.WriteString("arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nx-order: &order\n")
	for i := range 100 {
		fmt.Fprintf(&b, "  field%d: %s\n", i, strings.Repeat("v", 100))
	}
	b.WriteString("workflows:\n  - workflowId: w\n    steps:\n")
	for i := range 100 {
		fmt.Fprintf(&b, "      - {stepId: s%d, operationId: op, requestBody: {payload: *order}}\n", i)
	}
	steps := mustParse(t, b.String()).Workflows[0].Steps
	if len(steps) != 100 {
		t.Fatalf("got %d steps, want 100", len(steps))
	}
	for _, s := range steps {
		if payload, ok := s.RequestBody.Payload.(map[string]any); !ok || len(payload) != 100 {
			t.Fatalf("step %s: payload is a %T, want the 100 aliased fields", s.StepID, s.RequestBody.Payload)
		}
	}
}
