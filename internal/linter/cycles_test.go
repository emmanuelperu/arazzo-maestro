package linter

import (
	"fmt"
	"strings"
	"testing"
)

// stepsDoc builds one workflow whose step i depends on deps(i).
func stepsDoc(n int, deps func(i int) []int) string {
	var b strings.Builder
	b.WriteString("arazzo: \"1.1.0\"\nworkflows:\n  - workflowId: w\n    steps:\n")
	for i := range n {
		names := []string{}
		for _, d := range deps(i) {
			names = append(names, fmt.Sprintf("s%d", d))
		}
		fmt.Fprintf(&b, "      - { stepId: s%d, dependsOn: [%s] }\n", i, strings.Join(names, ", "))
	}
	return b.String()
}

// twoStepCycleDoc builds a two-step cycle between the YAML-quoted ids a
// and b.
func twoStepCycleDoc(a, b string) string {
	return "arazzo: \"1.1.0\"\nworkflows:\n  - workflowId: w\n    steps:\n" +
		"      - { stepId: " + a + ", dependsOn: [" + b + "] }\n" +
		"      - { stepId: " + b + ", dependsOn: [" + a + "] }\n"
}

func cycleFindings(issues []Issue) []Issue {
	var out []Issue
	for _, i := range issues {
		if strings.Contains(i.Message, "dependsOn cycle") {
			out = append(out, i)
		}
	}
	return out
}

func TestSemanticReportsOneBoundedFindingPerDependsOnCycle(t *testing.T) {
	const maxMessage = 1024
	tests := []struct {
		name  string
		src   string
		count int
	}{
		{
			name: "5,000-step ring",
			src: stepsDoc(5000, func(i int) []int {
				return []int{(i + 4999) % 5000}
			}),
			count: 1,
		},
		{
			name: "60 steps each depending on every other",
			src: stepsDoc(60, func(i int) []int {
				var deps []int
				for d := range 60 {
					if d != i {
						deps = append(deps, d)
					}
				}
				return deps
			}),
			count: 1,
		},
		{
			name:  "2-step cycle with 5,000-character ids",
			src:   twoStepCycleDoc(strings.Repeat("a", 5000), strings.Repeat("b", 5000)),
			count: 1,
		},
		{
			name:  "2-step cycle with ids full of control characters",
			src:   twoStepCycleDoc(`"`+strings.Repeat(`\x01\x1b`, 1000)+`"`, `"`+strings.Repeat(`\x02\x7f`, 1000)+`"`),
			count: 1,
		},
		{
			name: "two disjoint cycles",
			src: stepsDoc(5, func(i int) []int {
				return [][]int{{1}, {0}, {3}, {4}, {2}}[i]
			}),
			count: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found := cycleFindings(lintSemantic(mustParse(t, tt.src)))
			if len(found) != tt.count {
				t.Fatalf("got %d cycle findings, want %d", len(found), tt.count)
			}
			for _, f := range found {
				if len(f.String()) > maxMessage {
					t.Errorf("cycle finding is %d bytes, want at most %d: %.200s...", len(f.String()), maxMessage, f.String())
				}
			}
		})
	}
}
