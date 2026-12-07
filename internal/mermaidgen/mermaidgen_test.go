package mermaidgen

import (
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func TestGenerateSequentialHappyPath(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "checkout",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts"},
			{StepID: "pay", OperationID: "pay"},
		},
	}
	out := Generate(wf)

	for _, want := range []string{
		"flowchart TD",
		`s0["01 list<br/>listProducts"]`,
		`s1["02 pay<br/>pay"]`,
		"wfStart([Start])",
		"wfEnd([End])",
		"wfStart --> s0",
		"s0 --> s1",
		"s1 --> wfEnd",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateExplicitSuccessReplacesImplicitEdge(t *testing.T) {
	// step0 jumps over step1 on success: the implicit s0 --> s1 must not
	// be drawn, only the explicit s0 --> s2.
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "a", OnSuccess: []model.SuccessAction{{Type: "goto", StepID: "c"}}},
			{StepID: "b"},
			{StepID: "c"},
		},
	}
	out := Generate(wf)

	if !strings.Contains(out, "s0 --> s2") {
		t.Errorf("missing explicit success edge s0 --> s2\n---\n%s", out)
	}
	if strings.Contains(out, "s0 --> s1") {
		t.Errorf("implicit sequential edge should be suppressed by onSuccess\n---\n%s", out)
	}
}

func TestGenerateFailurePathsAreDotted(t *testing.T) {
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "add", OperationID: "addToCart"},
			{
				StepID:      "pay",
				OperationID: "processPayment",
				OnSuccess:   []model.SuccessAction{{Type: "end"}},
				OnFailure: []model.FailureAction{
					{Type: "retry", RetryLimit: 2, RetryLimitSet: true, RetryAfter: 2},
					{Type: "goto", StepID: "add"},
				},
			},
		},
	}
	out := Generate(wf)

	for _, want := range []string{
		"s0 --> s1",                        // implicit success on the first step
		"s1 --> wfEnd",                     // onSuccess end -> solid to End
		`s1 -. "retry x2 after 2s" .-> s1`, // retry self-loop, dotted
		`s1 -. "on failure" .-> s0`,        // onFailure goto, dotted
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateGotoOtherWorkflowDeclaresSubroutine(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "branch",
		Steps: []model.Step{
			{
				StepID:    "decide",
				OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "confirm-order"}},
			},
		},
	}
	out := Generate(wf)

	if !strings.Contains(out, `wf0[["confirm-order"]]`) {
		t.Errorf("missing external workflow subroutine node\n---\n%s", out)
	}
	if !strings.Contains(out, "s0 --> wf0") {
		t.Errorf("missing solid success edge to external workflow\n---\n%s", out)
	}
}

func TestGenerateRetryDefaultsToOne(t *testing.T) {
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "s", OnFailure: []model.FailureAction{{Type: "retry"}}}, // RetryLimitSet false
		},
	}
	out := Generate(wf)
	if !strings.Contains(out, `"retry x1"`) {
		t.Errorf("absent retryLimit should default to x1\n---\n%s", out)
	}
}

func TestGenerateEscapesDoubleQuotesInLabel(t *testing.T) {
	wf := model.Workflow{
		Steps: []model.Step{{StepID: `a"b`}},
	}
	out := Generate(wf)
	if strings.Contains(out, `a"b`) {
		t.Errorf("raw double quote leaked into a label\n---\n%s", out)
	}
	if !strings.Contains(out, "a#34;b") {
		t.Errorf("double quote should become the #34; entity\n---\n%s", out)
	}
}

func TestGenerateEmptyWorkflowLinksStartToEnd(t *testing.T) {
	out := Generate(model.Workflow{WorkflowID: "empty"})
	if !strings.Contains(out, "wfStart --> wfEnd") {
		t.Errorf("empty workflow should link start to end\n---\n%s", out)
	}
}

func TestGenerateLabelsOperationPathAndWorkflowSteps(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "mixed",
		Steps: []model.Step{
			{StepID: "by-path", OperationPath: "{$sourceDescriptions.shop.url}#/paths/~1pet~1findByStatus/get"},
			{StepID: "by-workflow", WorkflowID: "checkout"},
			{StepID: "opaque", OperationPath: "not-the-spec-form"},
			{StepID: "place", OperationID: "$sourceDescriptions.events.placeOrder", Action: "send"},
			{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/order~1confirmed", Action: "receive"},
		},
	}
	out := Generate(wf)
	for _, want := range []string{
		`s0["01 by-path<br/>GET /pet/findByStatus"]`,
		`s1["02 by-workflow<br/>workflow: checkout"]`,
		// An undecodable operationPath is shown raw, like the HTML renderer.
		`s2["03 opaque<br/>not-the-spec-form"]`,
		`s3["04 place<br/>send $sourceDescriptions.events.placeOrder"]`,
		`s4["05 confirm<br/>receive channel: order/confirmed"]`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestGenerateUnresolvedActionRefsKeepImplicitEdges(t *testing.T) {
	// A step whose only actions are unresolved component references must
	// not become a dead end: the implicit continue edge survives.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "a", OperationID: "opA",
				OnSuccess: []model.SuccessAction{{Reference: "$components.successActions.ghost"}},
				OnFailure: []model.FailureAction{{Reference: "$components.failureActions.ghost"}}},
			{StepID: "b", OperationID: "opB"},
		},
	}
	out := Generate(wf)
	if !strings.Contains(out, "s0 --> s1") {
		t.Errorf("implicit success edge missing:\n%s", out)
	}
	if strings.Contains(out, "on failure") {
		t.Errorf("unresolved failure ref must not draw an edge:\n%s", out)
	}
}

func TestGenerateInheritedActionsKeepImplicitChain(t *testing.T) {
	// A workflow-level success action is merged into every step; it must
	// draw its edge without disconnecting the step chain.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "a", OperationID: "opA",
				OnSuccess: []model.SuccessAction{{Name: "finish", Type: "end", Inherited: true}}},
			{StepID: "b", OperationID: "opB",
				OnSuccess: []model.SuccessAction{{Name: "finish", Type: "end", Inherited: true}}},
		},
	}
	out := Generate(wf)
	for _, want := range []string{"s0 --> s1", "s1 --> wfEnd", "s0 --> wfEnd"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing edge %q:\n%s", want, out)
		}
	}
}

func TestGenerateBrokenGotoIsADeadEnd(t *testing.T) {
	// A step's own goto to an unknown stepId draws no edge at all: the
	// implicit continue must not be fabricated in its place.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "a", OnSuccess: []model.SuccessAction{{Type: "goto", StepID: "does-not-exist"}}},
			{StepID: "b"},
		},
	}
	out := Generate(wf)
	if strings.Contains(out, "s0 --> s1") {
		t.Errorf("broken goto must not fall back to the implicit continue edge:\n%s", out)
	}
}

func TestGenerateRetryTargets(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "a", OnFailure: []model.FailureAction{{Type: "retry", WorkflowID: "refresh-auth"}}},
			{StepID: "b", OnFailure: []model.FailureAction{{Type: "retry", StepID: "a", RetryLimit: 3, RetryLimitSet: true}}},
			{StepID: "c", OnFailure: []model.FailureAction{{Type: "retry", StepID: "ghost"}}},
		},
	}
	out := Generate(wf)
	for _, want := range []string{
		`wf0[["refresh-auth"]]`,
		`s0 -. "retry x1" .-> wf0`,
		`s1 -. "retry x3" .-> s0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	for _, unwanted := range []string{`s0 -. "retry x1" .-> s0`, `s2 -. "retry x1" .->`} {
		if strings.Contains(out, unwanted) {
			t.Errorf("unexpected retry edge %q\n---\n%s", unwanted, out)
		}
	}
}

func TestGenerateConditionalSuccessKeepsImplicitEdge(t *testing.T) {
	cond := []model.SuccessCriterion{{Condition: "$statusCode == 202"}}
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "a", OnSuccess: []model.SuccessAction{{Type: "goto", StepID: "c", Criteria: cond}}},
			{StepID: "b", OnSuccess: []model.SuccessAction{{Type: "goto", StepID: "a", Criteria: cond}, {Type: "end"}}},
			{StepID: "c"},
		},
	}
	out := Generate(wf)
	for _, want := range []string{"s0 --> s2", "s0 --> s1", "s1 --> s0", "s1 --> wfEnd"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "s1 --> s2") {
		t.Errorf("an unconditional onSuccess must still replace the implicit edge\n---\n%s", out)
	}
}

func TestGenerateEscapesHostileLabels(t *testing.T) {
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "x<img src=y>&amp;", OperationID: "op\\path\t#34;\r\nnext`md`",
				OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: `<b>"wf"</b>`}}},
		},
	}
	out := Generate(wf)
	for _, want := range []string{
		`s0["01 x#60;img src=y#62;#38;amp;<br/>op\path #35;34; next#96;md#96;"]`,
		`wf0[["#60;b#62;#34;wf#34;#60;/b#62;"]]`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	if strings.Contains(out, "<img") || strings.Contains(out, "<b>") {
		t.Errorf("raw HTML leaked into a label\n---\n%s", out)
	}
}

func TestGenerateDistinctWorkflowsGetDistinctNodes(t *testing.T) {
	wf := model.Workflow{
		Steps: []model.Step{
			{StepID: "a", OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "foo-bar"}}},
			{StepID: "b", OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "foo_bar"}}},
			{StepID: "c", OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "foo-bar"}}},
		},
	}
	out := Generate(wf)
	for _, want := range []string{`wf0[["foo-bar"]]`, `wf1[["foo_bar"]]`, "s0 --> wf0", "s1 --> wf1", "s2 --> wf0"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	if strings.Count(out, "[[") != 2 {
		t.Errorf("each external workflow must be declared once\n---\n%s", out)
	}
}
