package model

import "testing"

func TestResolvedParameters(t *testing.T) {
	params := []Parameter{
		{Name: "kept", In: "header", Value: "v"},
		{Reference: "$components.parameters.ghost"},
	}
	out := ResolvedParameters(params)
	if len(out) != 1 || out[0].Name != "kept" {
		t.Errorf("ResolvedParameters = %v, want the resolved entry only", out)
	}
}

func TestOwnParameters(t *testing.T) {
	params := []Parameter{
		{Name: "own", In: "header", Value: "v"},
		{Name: "inherited", In: "header", Value: "d", Inherited: true},
	}
	out := OwnParameters(params)
	if len(out) != 1 || out[0].Name != "own" {
		t.Errorf("OwnParameters = %v, want the step's own entry only", out)
	}
}

func TestOutputNames(t *testing.T) {
	outs := []OutputEntry{{Name: "a"}, {Name: "b"}}
	if got := OutputNames(outs); got != "a, b" {
		t.Errorf("OutputNames = %q, want %q", got, "a, b")
	}
}

func TestOutputEntryRuntimeExpression(t *testing.T) {
	tests := []struct {
		name string
		out  OutputEntry
		want string
		ok   bool
	}{
		{"expression", OutputEntry{Expression: "$statusCode"}, "$statusCode", true},
		{"pointer selector", OutputEntry{Context: " $response.body ", Selector: "/a/0", SelectorType: "jsonpointer"}, "$response.body#/a/0", true},
		{"empty-key pointer", OutputEntry{Context: "$response.body", Selector: "/", SelectorType: "jsonpointer", SelectorVersion: "rfc6901"}, "$response.body#/", true},
		{"whole-document pointer", OutputEntry{Context: "$response.body", SelectorType: "jsonpointer"}, "$response.body", true},
		{"pointer without leading slash", OutputEntry{Context: "$response.body", Selector: "a", SelectorType: "jsonpointer"}, "", false},
		{"context already has a pointer", OutputEntry{Context: "$response.body#/a", Selector: "/b", SelectorType: "jsonpointer"}, "", false},
		{"unknown pointer version", OutputEntry{Context: "$response.body", Selector: "/a", SelectorType: "jsonpointer", SelectorVersion: "draft"}, "", false},
		{"jsonpath", OutputEntry{Context: "$response.body", Selector: "$.a", SelectorType: "jsonpath"}, "", false},
		{"xpath", OutputEntry{Context: "$response.body", Selector: "/a", SelectorType: "xpath"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.out.RuntimeExpression()
			if got != tt.want || ok != tt.ok {
				t.Errorf("RuntimeExpression() = %q, %v; want %q, %v", got, ok, tt.want, tt.ok)
			}
		})
	}
}

func TestInlineValues(t *testing.T) {
	s := Step{
		Parameters:  []Parameter{{Name: "p", Value: "$inputs.x"}},
		RequestBody: &RequestBody{Payload: map[string]any{"a": 1}},
	}
	effective := map[string]any{"a": 2}
	got := InlineValues(s, effective)
	if len(got) != 2 {
		t.Fatalf("len(InlineValues) = %d, want 2", len(got))
	}
	if got[0] != "$inputs.x" {
		t.Errorf("InlineValues[0] = %v", got[0])
	}
	// The body slot carries the post-replacement payload, not the raw one.
	if m, ok := got[1].(map[string]any); !ok || m["a"] != 2 {
		t.Errorf("InlineValues[1] = %v, want the effective payload", got[1])
	}
}

func TestInlineValuesWithoutBody(t *testing.T) {
	s := Step{Parameters: []Parameter{{Name: "p", Value: "v"}}}
	if got := InlineValues(s, nil); len(got) != 1 {
		t.Errorf("len(InlineValues) = %d, want 1 (no body slot)", len(got))
	}
}

func TestStepSelfRetry(t *testing.T) {
	cases := []struct {
		name      string
		actions   []FailureAction
		wantLimit int
		wantOK    bool
	}{
		{"none", nil, 0, false},
		{"no stepId defaults to one retry", []FailureAction{{Type: "retry"}}, 1, true},
		{"own stepId with explicit limit", []FailureAction{{Type: "retry", StepID: "poll", RetryLimit: 5, RetryLimitSet: true}}, 5, true},
		{"explicit zero", []FailureAction{{Type: "retry", RetryLimit: 0, RetryLimitSet: true}}, 0, true},
		{"other step is skipped", []FailureAction{{Type: "retry", StepID: "other"}}, 0, false},
		{"other workflow is skipped", []FailureAction{{Type: "retry", WorkflowID: "wf"}}, 0, false},
		{"first self retry wins", []FailureAction{{Type: "end", Criteria: []SuccessCriterion{{Condition: "$statusCode == 400"}}}, {Type: "retry", RetryLimit: 3, RetryLimitSet: true}, {Type: "retry"}}, 3, true},
		{"unconditional end first makes the retry unreachable", []FailureAction{{Type: "end"}, {Type: "retry"}}, 0, false},
		{"unconditional goto first makes the retry unreachable", []FailureAction{{Type: "goto", StepID: "other"}, {Type: "retry"}}, 0, false},
		{"unresolved reference does not block", []FailureAction{{Reference: "$components.failureActions.ghost"}, {Type: "retry"}}, 1, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, limit, ok := Step{StepID: "poll", OnFailure: c.actions}.SelfRetry()
			if ok != c.wantOK || limit != c.wantLimit {
				t.Fatalf("SelfRetry() = %d, %v; want %d, %v", limit, ok, c.wantLimit, c.wantOK)
			}
		})
	}
}

func TestWorkflowFileNameRejectsEscapingIDs(t *testing.T) {
	for _, id := range []string{"", "..", "../escaped", "a/b", `a\b`, "/abs"} {
		if name, err := (Workflow{WorkflowID: id}).FileName(".html"); err == nil {
			t.Errorf("FileName(%q) = %q, want an error", id, name)
		}
	}
	if name, err := (Workflow{WorkflowID: "place-order_2"}).FileName(".hurl"); err != nil || name != "place-order_2.hurl" {
		t.Errorf("FileName = %q, %v", name, err)
	}
}

func TestSuccessCriterionDescribeAndIsSimple(t *testing.T) {
	cases := []struct {
		c        SuccessCriterion
		describe string
		simple   bool
	}{
		{SuccessCriterion{Condition: "$statusCode == 200"}, "$statusCode == 200", true},
		{SuccessCriterion{Condition: "x", Type: "simple"}, "[simple] x", true},
		{SuccessCriterion{Condition: "^ok$", Context: "$response.body", Type: "regex"}, "[regex] ^ok$  (context: $response.body)", false},
		{SuccessCriterion{Condition: "$.id", Type: "jsonpath", TypeVersion: "rfc9535"}, "[jsonpath rfc9535] $.id", false},
		{SuccessCriterion{Condition: "x", TypeVersion: "draft"}, "[draft] x", false},
	}
	for _, c := range cases {
		if got := c.c.Describe(); got != c.describe {
			t.Errorf("Describe(%+v) = %q, want %q", c.c, got, c.describe)
		}
		if got := c.c.IsSimple(); got != c.simple {
			t.Errorf("IsSimple(%+v) = %v, want %v", c.c, got, c.simple)
		}
	}
}

func TestInputPropertyTypeLabel(t *testing.T) {
	cases := map[string]InputProperty{
		"string":           {Type: "string"},
		"string, required": {Type: "string", Required: true},
		"required":         {Required: true},
		"":                 {},
	}
	for want, in := range cases {
		if got := in.TypeLabel(); got != want {
			t.Errorf("TypeLabel(%+v) = %q, want %q", in, got, want)
		}
	}
}

func TestStepAsyncKind(t *testing.T) {
	cases := []struct {
		step  Step
		async bool
		kind  string
	}{
		{Step{OperationID: "op"}, false, "AsyncAPI step"},
		{Step{ChannelPath: "{$sourceDescriptions.ev.url}#/channels/c"}, true, "AsyncAPI step"},
		{Step{Action: "receive"}, true, "AsyncAPI receive step"},
	}
	for _, c := range cases {
		if got := c.step.IsAsync(); got != c.async {
			t.Errorf("IsAsync(%+v) = %v, want %v", c.step, got, c.async)
		}
		if got := c.step.AsyncKind(); got != c.kind {
			t.Errorf("AsyncKind(%+v) = %q, want %q", c.step, got, c.kind)
		}
	}
}

func TestSuccessPathDegradesOnActionsItCannotFollow(t *testing.T) {
	cases := []struct {
		name        string
		onSuccess   []SuccessAction
		wantSteps   int
		wantWarning string
	}{
		{"goto unknown step", []SuccessAction{{Type: "goto", StepID: "ghost"}}, 1, "step a goes to unknown step ghost; the path stops there"},
		{"unresolved reference", []SuccessAction{{Reference: "$components.successActions.ghost"}}, 2, "no onSuccess action of step a applies unconditionally; the path continues in document order"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wf := Workflow{Steps: []Step{{StepID: "a", OnSuccess: c.onSuccess}, {StepID: "b"}}}
			path := wf.SuccessPath()
			if len(path.Steps) != c.wantSteps || len(path.Warnings) != 1 || path.Warnings[0] != c.wantWarning {
				t.Errorf("SuccessPath = %d steps, warnings %q; want %d steps, warning %q", len(path.Steps), path.Warnings, c.wantSteps, c.wantWarning)
			}
		})
	}
}

func TestWorkflowFileNameRejectsControlCharacters(t *testing.T) {
	for _, id := range []string{"wf\x1b[2J", "wf\nOK: all good", "wf\r", "wf\tx", "wf\x00", "wf\x7f", "wf\u0085"} {
		if name, err := (Workflow{WorkflowID: id}).FileName(".html"); err == nil {
			t.Errorf("FileName(%q) = %q, want an error", id, name)
		}
	}
	if name, err := (Workflow{WorkflowID: "café-commande"}).FileName(".md"); err != nil || name != "café-commande.md" {
		t.Errorf("a non-ASCII id without control characters should stay valid, FileName = %q, %v", name, err)
	}
}
