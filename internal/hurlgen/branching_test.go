package hurlgen

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

var hurlRequestLine = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|TRACE|CONNECT) `)

// requestedSteps lists, in file order, the step of every request line:
// the id of the closest `# Step:` marker above it, or "" when a request
// line has no marker of its own (an injected or duplicated request).
func requestedSteps(out string) []string {
	var steps []string
	current := ""
	for line := range strings.SplitSeq(out, "\n") {
		if id, ok := strings.CutPrefix(line, "# Step: "); ok {
			current = id
			continue
		}
		if hurlRequestLine.MatchString(line) {
			steps = append(steps, current)
			current = ""
		}
	}
	return steps
}

// fileHeader is the comment block Generate writes before the first step.
func fileHeader(out string) string {
	header, _, _ := strings.Cut(out, "\n\n")
	return header + "\n"
}

func headerWarnings(out string) []string {
	var warnings []string
	for line := range strings.SplitSeq(fileHeader(out), "\n") {
		if strings.HasPrefix(line, "# warning") {
			warnings = append(warnings, line)
		}
	}
	return warnings
}

func assertWarningNames(t *testing.T, out, name string) {
	t.Helper()
	for _, w := range headerWarnings(out) {
		if strings.Contains(w, name) {
			return
		}
	}
	t.Errorf("no header warning names %q\n--- output ---\n%s\n--- end ---", name, out)
}

func pingStep(id string, onSuccess ...model.SuccessAction) model.Step {
	return model.Step{StepID: id, OperationID: "ping", OnSuccess: onSuccess}
}

func gotoStep(id string) model.SuccessAction {
	return model.SuccessAction{Name: "to-" + id, Type: "goto", StepID: id}
}

func endWorkflow() model.SuccessAction {
	return model.SuccessAction{Name: "done", Type: "end"}
}

func generateBranching(t *testing.T, steps ...model.Step) string {
	t.Helper()
	out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: steps},
		map[string]*oasresolver.Source{"api": loadSource(t, noServerSpec)})
	if err != nil {
		t.Fatal(err)
	}
	assertHurlParses(t, out)
	return out
}

func assertRequestedSteps(t *testing.T, out string, want ...string) {
	t.Helper()
	if got := requestedSteps(out); !slices.Equal(got, want) {
		t.Errorf("requests for steps %q, want %q\n--- output ---\n%s\n--- end ---", got, want, out)
	}
}

func assertNotGenerated(t *testing.T, out, stepID, reason string) {
	t.Helper()
	assertContains(t, fileHeader(out), "# not generated: step "+stepID+" "+reason+"\n")
}

const (
	reachedByGoto  = "is only reachable through onFailure/goto"
	offSuccessPath = "is not on the success path"
)

func TestGenerateFollowsOnSuccessGotoForwardAndBackward(t *testing.T) {
	t.Run("forward skips the steps in between", func(t *testing.T) {
		out := generateBranching(t,
			pingStep("first", gotoStep("third")),
			pingStep("second"),
			pingStep("third"),
		)
		assertRequestedSteps(t, out, "first", "third")
		assertNotGenerated(t, out, "second", offSuccessPath)
	})
	t.Run("backward jumps to an earlier step", func(t *testing.T) {
		out := generateBranching(t,
			pingStep("first", gotoStep("third")),
			pingStep("second", endWorkflow()),
			pingStep("third", gotoStep("second")),
		)
		assertRequestedSteps(t, out, "first", "third", "second")
		assertNotContains(t, out, "not generated:")
	})
	t.Run("step targeted only by onFailure goto", func(t *testing.T) {
		first := pingStep("first", gotoStep("third"))
		first.OnFailure = []model.FailureAction{{Name: "declined", Type: "goto", StepID: "rescue"}}
		out := generateBranching(t, first, pingStep("rescue"), pingStep("third"))
		assertRequestedSteps(t, out, "first", "third")
		assertNotGenerated(t, out, "rescue", reachedByGoto)
	})
	t.Run("step targeted by a goto off the path", func(t *testing.T) {
		out := generateBranching(t,
			pingStep("first", endWorkflow()),
			pingStep("orphan", gotoStep("target")),
			pingStep("target"),
		)
		assertRequestedSteps(t, out, "first")
		assertNotGenerated(t, out, "orphan", offSuccessPath)
		assertNotGenerated(t, out, "target", reachedByGoto)
	})
}

func TestGenerateStopsAtOnSuccessEnd(t *testing.T) {
	out := generateBranching(t,
		pingStep("first"),
		pingStep("second", endWorkflow()),
		pingStep("third"),
		pingStep("fourth"),
	)
	assertRequestedSteps(t, out, "first", "second")
	assertNotGenerated(t, out, "third", offSuccessPath)
	assertNotGenerated(t, out, "fourth", offSuccessPath)
}

func TestGenerateKeepsLinearWorkflowsInDocumentOrder(t *testing.T) {
	linear := []model.Step{pingStep("first"), pingStep("second"), pingStep("third")}
	withFailureEnd := slices.Clone(linear)
	withFailureEnd[0].OnFailure = []model.FailureAction{{Name: "stop", Type: "end"}}
	for name, steps := range map[string][]model.Step{"no actions": linear, "onFailure end only": withFailureEnd} {
		t.Run(name, func(t *testing.T) {
			out := generateBranching(t, steps...)
			assertRequestedSteps(t, out, "first", "second", "third")
			assertNotContains(t, out, "not generated:")
			assertNotContains(t, out, "warning")
		})
	}
}

func TestGenerateStopsBeforeRevisitingAStep(t *testing.T) {
	out := generateBranching(t,
		pingStep("start"),
		pingStep("loop-back", gotoStep("start")),
		pingStep("after"),
	)
	assertRequestedSteps(t, out, "start", "loop-back")
	assertWarningNames(t, out, "start")
	assertNotGenerated(t, out, "after", offSuccessPath)
}

func TestGenerateFollowsTheFirstUnconditionalSuccessAction(t *testing.T) {
	conditional := func(a model.SuccessAction) model.SuccessAction {
		a.Criteria = []model.SuccessCriterion{{Condition: "$statusCode == 201"}}
		return a
	}
	t.Run("conditional actions before it are skipped", func(t *testing.T) {
		out := generateBranching(t,
			pingStep("first", conditional(gotoStep("second")), conditional(endWorkflow()), gotoStep("fourth")),
			pingStep("second"),
			pingStep("third"),
			pingStep("fourth"),
		)
		assertRequestedSteps(t, out, "first", "fourth")
		assertWarningNames(t, out, "first")
		assertNotGenerated(t, out, "second", reachedByGoto)
		assertNotGenerated(t, out, "third", offSuccessPath)
	})
	t.Run("only conditional actions fall back to document order locally", func(t *testing.T) {
		out := generateBranching(t,
			pingStep("decide", conditional(gotoStep("branch")), conditional(endWorkflow())),
			pingStep("next", gotoStep("last")),
			pingStep("branch"),
			pingStep("last"),
		)
		assertRequestedSteps(t, out, "decide", "next", "last")
		assertWarningNames(t, out, "decide")
		assertNotGenerated(t, out, "branch", reachedByGoto)
	})
}

func TestGenerateStopsAtGotoAnotherWorkflow(t *testing.T) {
	out := generateBranching(t,
		pingStep("first", model.SuccessAction{Name: "handoff", Type: "goto", WorkflowID: "refund-flow"}),
		pingStep("second"),
	)
	assertRequestedSteps(t, out, "first")
	assertWarningNames(t, out, "refund-flow")
	assertContains(t, fileHeader(out), "# not generated: step second ")
}

func TestGenerateKeepsHostileIdsInsideNotGeneratedLines(t *testing.T) {
	for _, hostile := range []string{
		"evil\nGET http://evil.test",
		"cr\r\nPOST http://evil.test",
		"hash # {{x}} `tick` \"q\"",
		"slash // */ end",
		"../etc/passwd",
		"café   next",
	} {
		t.Run(hostile, func(t *testing.T) {
			start := pingStep("start", model.SuccessAction{Name: "handoff", Type: "goto", WorkflowID: hostile})
			start.OnFailure = []model.FailureAction{{Name: "declined", Type: "goto", StepID: hostile}}
			out := generateBranching(t, start, pingStep(hostile), pingStep("tail"))

			assertRequestedSteps(t, out, "start")
			firstLine, _, _ := strings.Cut(strings.ReplaceAll(hostile, "\r", "\n"), "\n")
			assertContains(t, fileHeader(out), "# not generated: step "+firstLine)
			assertNotGenerated(t, out, "tail", offSuccessPath)
			assertWarningNames(t, out, firstLine)
			header, _, found := strings.Cut(out, "# Step: start\n")
			if !found {
				t.Fatalf("no marker for step start\n%s", out)
			}
			for line := range strings.SplitSeq(header, "\n") {
				if line != "" && !strings.HasPrefix(line, "#") {
					t.Errorf("line %q escapes the header comments\n--- output ---\n%s", line, out)
				}
			}
		})
	}
}

func TestGenerateWarnsAboutSuccessActionsSkippedBeforeTheDecidingOne(t *testing.T) {
	cases := []struct {
		name    string
		skipped model.SuccessAction
	}{
		{"conditional end", model.SuccessAction{Name: "created", Type: "end", Criteria: []model.SuccessCriterion{{Condition: "$statusCode == 201"}}}},
		{"unresolved reference", model.SuccessAction{Reference: "$components.successActions.missing"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := generateBranching(t,
				pingStep("decide", c.skipped, gotoStep("last")),
				pingStep("middle"),
				pingStep("last"),
			)
			assertRequestedSteps(t, out, "decide", "last")
			assertWarningNames(t, out, "decide")
		})
	}
}
