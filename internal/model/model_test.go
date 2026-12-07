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
		{"first self retry wins", []FailureAction{{Type: "end"}, {Type: "retry", RetryLimit: 3, RetryLimitSet: true}, {Type: "retry"}}, 3, true},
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
