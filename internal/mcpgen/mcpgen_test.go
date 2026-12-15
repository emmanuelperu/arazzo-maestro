package mcpgen

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// generateTools runs Generate on doc's workflows and decodes the result
// into one raw-field map per tool, so a test can tell an omitted key
// from an empty one.
func generateTools(t *testing.T, doc *model.ArazzoDocument) ([]map[string]json.RawMessage, []string) {
	t.Helper()
	out, warnings, err := Generate(doc, doc.Workflows)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, out)
	}
	if len(top) != 1 || top["tools"] == nil {
		t.Fatalf("want a tools/list result with only a tools key, got keys of %s", out)
	}
	var tools []map[string]json.RawMessage
	if err := json.Unmarshal(top["tools"], &tools); err != nil {
		t.Fatalf("tools is not an array of objects: %v\n%s", err, out)
	}
	return tools, warnings
}

func stringField(t *testing.T, tool map[string]json.RawMessage, key string) string {
	t.Helper()
	raw, ok := tool[key]
	if !ok {
		t.Fatalf("tool has no %q key: %v", key, tool)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("tool %q is not a string: %s", key, raw)
	}
	return s
}

func TestGenerateListsOneToolPerWorkflowInDocumentOrder(t *testing.T) {
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{
		{WorkflowID: "zeta", Summary: "Zeta summary", Description: "Zeta description"},
		{WorkflowID: "alpha", Summary: "Alpha summary"},
		{WorkflowID: "mid", Description: "Mid description"},
		{WorkflowID: "bare"},
	}}
	tools, _ := generateTools(t, doc)
	if len(tools) != 4 {
		t.Fatalf("want 4 tools, got %d", len(tools))
	}
	for i, want := range []string{"zeta", "alpha", "mid", "bare"} {
		if got := stringField(t, tools[i], "name"); got != want {
			t.Errorf("tool %d name = %q, want %q (document order)", i, got, want)
		}
	}

	if got := stringField(t, tools[0], "title"); got != "Zeta summary" {
		t.Errorf("title = %q, want the workflow summary", got)
	}
	if got := stringField(t, tools[0], "description"); got != "Zeta description" {
		t.Errorf("description = %q, want the workflow description", got)
	}
	if _, ok := tools[1]["description"]; ok {
		t.Errorf("description must be omitted without description nor outputs: %v", tools[1])
	}
	if _, ok := tools[2]["title"]; ok {
		t.Errorf("title must be omitted without a summary: %v", tools[2])
	}
	for _, key := range []string{"title", "description"} {
		if _, ok := tools[3][key]; ok {
			t.Errorf("%s must be omitted for a bare workflow: %v", key, tools[3])
		}
	}
	for i, tool := range tools {
		if _, ok := tool["outputSchema"]; ok {
			t.Errorf("tool %d has an outputSchema; outputs are untyped runtime expressions", i)
		}
	}
}

func TestGenerateUsesAnEmptyObjectSchemaWithoutInputs(t *testing.T) {
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{{WorkflowID: "no-inputs"}}}
	tools, _ := generateTools(t, doc)
	var got any
	if err := json.Unmarshal(tools[0]["inputSchema"], &got); err != nil {
		t.Fatalf("inputSchema missing or invalid: %v", err)
	}
	want := map[string]any{"type": "object", "additionalProperties": false}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("inputSchema = %v, want %v", got, want)
	}
}

func TestGenerateAppendsOutputNamesToDescription(t *testing.T) {
	outputs := []model.OutputEntry{
		{Name: "orderId", Expression: "$steps.a.outputs.id"},
		{Name: "total", Expression: "$steps.a.outputs.total"},
	}
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{
		{WorkflowID: "with-description", Description: "Places an order.", Outputs: outputs},
		{WorkflowID: "outputs-only", Outputs: outputs},
	}}
	tools, _ := generateTools(t, doc)

	described := stringField(t, tools[0], "description")
	if !strings.HasPrefix(described, "Places an order.") {
		t.Errorf("description must start with the workflow description, got %q", described)
	}
	outputsOnly := stringField(t, tools[1], "description")
	for _, desc := range []string{described, outputsOnly} {
		first, second := strings.Index(desc, "orderId"), strings.Index(desc, "total")
		if first < 0 || second < 0 || second < first {
			t.Errorf("description must list the output names in order, got %q", desc)
		}
		if strings.Contains(desc, "$steps.") {
			t.Errorf("description lists output names, not their expressions, got %q", desc)
		}
	}
}

func TestGenerateWarnsOnDiscouragedToolNames(t *testing.T) {
	cases := []struct {
		name     string
		ids      []string
		warnedID string
	}{
		{"space", []string{"place order"}, "place order"},
		{"slash", []string{"a/b"}, "a/b"},
		{"colon", []string{"ns:op"}, "ns:op"},
		{"non-ascii", []string{"commande-validée"}, "commande-validée"},
		{"too long", []string{strings.Repeat("a", 129)}, strings.Repeat("a", 129)},
		{"duplicate", []string{"dup", "dup"}, "dup"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &model.ArazzoDocument{}
			for _, id := range tc.ids {
				doc.Workflows = append(doc.Workflows, model.Workflow{WorkflowID: id})
			}
			tools, warnings := generateTools(t, doc)
			if len(tools) != len(tc.ids) {
				t.Errorf("want every tool written, got %d of %d", len(tools), len(tc.ids))
			}
			if !anyContains(warnings, tc.warnedID) {
				t.Errorf("want a warning naming %q, got %q", tc.warnedID, warnings)
			}
		})
	}
}

func TestGenerateDoesNotWarnOnConformingToolNames(t *testing.T) {
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{
		{WorkflowID: "Place_order.v2-final"},
		{WorkflowID: strings.Repeat("a", 128)},
		{WorkflowID: "x"},
	}}
	if _, warnings := generateTools(t, doc); len(warnings) != 0 {
		t.Errorf("no warning expected for names MCP accepts, got %q", warnings)
	}
}

func TestGenerateIsDeterministic(t *testing.T) {
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{
		{WorkflowID: "b", Summary: "s", Description: "d", Outputs: []model.OutputEntry{{Name: "x", Expression: "$steps.a.outputs.x"}}},
		{WorkflowID: "a"},
	}}
	first, _, err := Generate(doc, doc.Workflows)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for range 5 {
		again, _, err := Generate(doc, doc.Workflows)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if !bytes.Equal(first, again) {
			t.Fatalf("output differs between runs:\n%s\n---\n%s", first, again)
		}
	}
}

func anyContains(warnings []string, s string) bool {
	for _, w := range warnings {
		if strings.Contains(w, s) {
			return true
		}
	}
	return false
}

func TestGenerateTrimsTrailingWhitespaceFromDescription(t *testing.T) {
	outputs := []model.OutputEntry{{Name: "orderId", Expression: "$steps.a.outputs.id"}}
	cases := []struct {
		name        string
		description string
		outputs     []model.OutputEntry
		want        string
	}{
		{"block scalar newline without outputs", "Places an order.\n", nil, "Places an order."},
		{"spaces and newlines without outputs", "Places an order. \t\n\n", nil, "Places an order."},
		{"block scalar newline with outputs", "Places an order.\n", outputs, "Places an order.\n\nOutputs: orderId"},
		{"spaces and newlines with outputs", "Places an order. \t\n\n", outputs, "Places an order.\n\nOutputs: orderId"},
		{"inner newlines kept", "Line one.\n\nLine two.\n", nil, "Line one.\n\nLine two."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &model.ArazzoDocument{Workflows: []model.Workflow{
				{WorkflowID: "wf", Description: tc.description, Outputs: tc.outputs},
			}}
			tools, _ := generateTools(t, doc)
			if got := stringField(t, tools[0], "description"); got != tc.want {
				t.Errorf("description = %q, want %q", got, tc.want)
			}
		})
	}
}
