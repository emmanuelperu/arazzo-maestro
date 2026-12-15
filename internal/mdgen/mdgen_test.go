package mdgen

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

const itemSpec = `
openapi: "3.1.0"
info: { title: Items, version: "1.0.0" }
servers:
  - url: https://items.example.test
paths:
  /items/{id}:
    get:
      operationId: getItem
      responses: { "200": { description: ok } }
  /items:
    post:
      operationId: createItem
      responses: { "201": { description: created } }
`

func loadSource(t *testing.T, spec string) *oasresolver.Source {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	src, err := oasresolver.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return src
}

func assertContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

// section returns the part of out that starts at the first occurrence of
// from and stops before the first later occurrence of to ("" means the
// end of out), so assertions can target one step without fixing a layout.
func section(t *testing.T, out, from, to string) string {
	t.Helper()
	start := strings.Index(out, from)
	if start < 0 {
		t.Fatalf("output missing %q\n---\n%s", from, out)
	}
	rest := out[start:]
	if to == "" {
		return rest
	}
	end := strings.Index(rest[len(from):], to)
	if end < 0 {
		t.Fatalf("output missing %q after %q\n---\n%s", to, from, out)
	}
	return rest[:len(from)+end]
}

func assertInOrder(t *testing.T, out string, tokens ...string) {
	t.Helper()
	last := -1
	for _, tok := range tokens {
		i := strings.Index(out, tok)
		if i < 0 {
			t.Errorf("output missing %q\n---\n%s", tok, out)
			return
		}
		if i <= last {
			t.Errorf("%q is out of document order (want %q)\n---\n%s", tok, tokens, out)
			return
		}
		last = i
	}
}

func TestGenerateStatesWorkflowIdentity(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID:  "place-order",
		Summary:     "Place an order for a known item",
		Description: "Creates the item then reads it back.",
		Steps:       []model.Step{{StepID: "create", OperationID: "createItem"}},
	}, nil)
	assertContains(t, out, "place-order", "Place an order for a known item", "Creates the item then reads it back.")
}

func TestGenerateListsInputsWithType(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "itemName", Type: "string", Required: true},
			{Name: "quantity", Type: "integer"},
		},
		Steps: []model.Step{{StepID: "create", OperationID: "createItem"}},
	}, nil)
	assertContains(t, out, "itemName", "string", "quantity", "integer")
	assertInOrder(t, out, "itemName", "quantity")
}

func TestGenerateMarksRequiredInputs(t *testing.T) {
	gen := func(required bool) string {
		return Generate(model.Workflow{
			WorkflowID: "wf",
			Inputs:     []model.InputProperty{{Name: "itemName", Type: "string", Required: required}},
			Steps:      []model.Step{{StepID: "create", OperationID: "createItem"}},
		}, nil)
	}
	required, optional := gen(true), gen(false)
	if required == optional {
		t.Fatalf("a required input must render differently from an optional one\n---\n%s", required)
	}
	if !regexp.MustCompile(`(?i)\b(required|yes)\b`).MatchString(section(t, required, "itemName", "")) {
		t.Errorf("required input not marked as required\n---\n%s", required)
	}
}

func TestGenerateKeepsStepsInDocumentOrder(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "zeta-step", OperationID: "opZeta"},
			{StepID: "alpha-step", OperationID: "opAlpha"},
			{StepID: "mid-step", OperationID: "opMid"},
		},
	}, nil)
	assertInOrder(t, out, "zeta-step", "alpha-step", "mid-step")
}

func TestGenerateResolvesOperationThroughSource(t *testing.T) {
	sources := map[string]*oasresolver.Source{"catalog-api": loadSource(t, itemSpec)}
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "by-id", OperationID: "createItem"},
			{StepID: "by-path", OperationPath: "{$sourceDescriptions.catalog-api.url}#/paths/~1items~1{id}/get"},
		},
	}, sources)

	byID := section(t, out, "by-id", "by-path")
	assertContains(t, byID, "POST", "/items", "catalog-api")
	byPath := section(t, out, "by-path", "")
	assertContains(t, byPath, "GET", "/items/{id}")
}

func TestGenerateShowsRawReferenceWhenUnresolved(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "by-id", OperationID: "createItem"},
			{StepID: "by-path", OperationPath: "{$sourceDescriptions.items.url}#/paths/~1items/post"},
			{StepID: "by-workflow", WorkflowID: "refresh-token"},
		},
	}, nil)
	assertContains(t, section(t, out, "by-id", "by-path"), "createItem")
	assertContains(t, section(t, out, "by-path", "by-workflow"), "{$sourceDescriptions.items.url}#/paths/~1items/post")
	assertContains(t, section(t, out, "by-workflow", ""), "refresh-token")
	if strings.Contains(section(t, out, "by-id", "by-path"), "POST") {
		t.Errorf("an unresolved operationId must not invent an HTTP method\n---\n%s", out)
	}
}

func TestGenerateListsParameters(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "read",
			OperationID: "getItem",
			Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "$steps.create.outputs.itemId"},
				{Name: "X-Trace", In: "header", Value: "trace-42"},
			},
		}},
	}, nil)
	assertContains(t, out, "id", "path", "$steps.create.outputs.itemId", "X-Trace", "header", "trace-42")
	assertInOrder(t, out, "$steps.create.outputs.itemId", "X-Trace")
}

func TestGenerateDescribesRequestBody(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createItem",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload:     map[string]any{"name": "$inputs.itemName", "quantity": 2},
				Replacements: []model.Replacement{
					{Target: "/quantity", Value: "$inputs.quantity"},
				},
			},
		}},
	}, nil)
	assertContains(t, out, "application/json", "name", "$inputs.itemName", "quantity", "/quantity", "$inputs.quantity")
}

func TestGenerateListsSuccessCriteria(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createItem",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: "$statusCode == 201"},
				{Condition: "^ok$", Context: "$response.body#/status", Type: "regex"},
			},
		}},
	}, nil)
	assertContains(t, out, "$statusCode == 201", "^ok$", "$response.body#/status", "regex")
}

func TestGenerateDescribesDeclaredActions(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "poll-status",
				OperationID: "getItem",
				OnSuccess: []model.SuccessAction{
					{Type: "goto", StepID: "finish-step", Criteria: []model.SuccessCriterion{{Condition: "$response.body#/state == 'done'"}}},
				},
				OnFailure: []model.FailureAction{
					{Type: "retry", RetryAfter: 2.5, RetryLimit: 7, RetryLimitSet: true},
					{Type: "goto", WorkflowID: "recover-workflow"},
				},
			},
			{StepID: "finish-step", OperationID: "createItem", OnSuccess: []model.SuccessAction{{Type: "end"}}},
		},
	}, nil)
	// The second step is the only one calling createItem, so the first
	// step's section ends there, after its goto target "finish-step".
	poll := section(t, out, "poll-status", "createItem")
	assertContains(t, poll, "goto", "finish-step", "retry", "2.5", "7", "$response.body#/state == 'done'", "recover-workflow")
	assertContains(t, section(t, out, "createItem", ""), "end")
}

func TestGenerateStatesSpecDefaultsForOmittedActions(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "first-step", OperationID: "createItem"},
			{
				StepID:      "second-step",
				OperationID: "getItem",
				OnSuccess:   []model.SuccessAction{{Type: "end"}},
				OnFailure:   []model.FailureAction{{Type: "end"}},
			},
		},
	}, nil)
	first := strings.ToLower(section(t, out, "first-step", "second-step"))
	for _, want := range []string{"next sequential step", "break and return"} {
		if !strings.Contains(first, want) {
			t.Errorf("a step with no onSuccess/onFailure must state the spec default %q\n---\n%s", want, out)
		}
	}
	second := strings.ToLower(section(t, out, "second-step", ""))
	for _, unwanted := range []string{"next sequential step", "break and return"} {
		if strings.Contains(second, unwanted) {
			t.Errorf("a step with declared actions must not claim the default %q\n---\n%s", unwanted, out)
		}
	}
}

func TestGenerateListsOutputsInDocumentOrder(t *testing.T) {
	out := Generate(model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createItem",
			Outputs: []model.OutputEntry{
				{Name: "zz-item-id", Expression: "$response.body#/id"},
				{Name: "aa-location", Expression: "$response.header.Location"},
			},
		}},
		Outputs: []model.OutputEntry{
			{Name: "yy-final-id", Expression: "$steps.create.outputs.zz-item-id"},
			{Name: "bb-final-location", Expression: "$steps.create.outputs.aa-location"},
		},
	}, nil)
	assertContains(t, out, "$response.body#/id", "$response.header.Location")
	assertInOrder(t, out, "zz-item-id", "aa-location", "yy-final-id", "bb-final-location")
	assertInOrder(t, out, "yy-final-id", "$steps.create.outputs.zz-item-id", "bb-final-location", "$steps.create.outputs.aa-location")
}

func TestGenerateIsDeterministic(t *testing.T) {
	payload := map[string]any{}
	for _, k := range []string{"k1", "k2", "k3", "k4", "k5", "k6", "k7", "k8", "k9", "k10"} {
		payload[k] = map[string]any{"a": k, "b": []any{k, 1, true}}
	}
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "b", Type: "string"}, {Name: "a", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createItem",
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: payload},
			Outputs:     []model.OutputEntry{{Name: "z", Expression: "$statusCode"}, {Name: "a", Expression: "$url"}},
		}},
	}
	sources := map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)}
	first := Generate(wf, sources)
	if first == "" {
		t.Fatal("empty output")
	}
	for range 20 {
		if got := Generate(wf, sources); got != first {
			t.Fatalf("two runs differ\n--- first ---\n%s\n--- later ---\n%s", first, got)
		}
	}
}
