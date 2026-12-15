package mcpgen

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func TestGenerateResolvesInputsRefs(t *testing.T) {
	components := map[string]any{
		"order":   map[string]any{"type": "object", "properties": map[string]any{"address": map[string]any{"$ref": "#/components/inputs/address"}}},
		"address": map[string]any{"type": "string"},
		"loop":    map[string]any{"type": "object", "properties": map[string]any{"self": map[string]any{"$ref": "#/components/inputs/loop"}}},
		"ping":    map[string]any{"type": "object", "properties": map[string]any{"pong": map[string]any{"$ref": "#/components/inputs/pong"}}},
		"pong":    map[string]any{"type": "object", "properties": map[string]any{"ping": map[string]any{"$ref": "#/components/inputs/ping"}}},
	}
	cases := []struct {
		name        string
		schema      any
		want        string
		wantWarning string
	}{
		{
			name:   "nested component refs inlined",
			schema: map[string]any{"$ref": "#/components/inputs/order"},
			want:   `{"type": "object", "properties": {"address": {"type": "string"}}}`,
		},
		{
			name:   "ref with siblings moves to allOf",
			schema: map[string]any{"description": "d", "allOf": []any{map[string]any{"required": []any{"x"}}}, "$ref": "#/components/inputs/address"},
			want:   `{"description": "d", "allOf": [{"required": ["x"]}, {"type": "string"}]}`,
		},
		{
			name:        "cycle kept as a ref",
			schema:      map[string]any{"$ref": "#/components/inputs/loop"},
			want:        `{"type": "object", "properties": {"self": {"$ref": "#/components/inputs/loop"}}}`,
			wantWarning: `$ref "#/components/inputs/loop"`,
		},
		{
			name:        "mutual cycle kept as a ref",
			schema:      map[string]any{"$ref": "#/components/inputs/ping"},
			want:        `{"type": "object", "properties": {"pong": {"type": "object", "properties": {"ping": {"$ref": "#/components/inputs/ping"}}}}}`,
			wantWarning: `$ref "#/components/inputs/ping" is kept as is`,
		},
		{
			name:        "sub-pointer into a component kept as a ref",
			schema:      map[string]any{"$ref": "#/components/inputs/order/properties/address"},
			want:        `{"$ref": "#/components/inputs/order/properties/address"}`,
			wantWarning: "only whole-component references are inlined",
		},
		{
			name:        "missing component kept as a ref",
			schema:      map[string]any{"$ref": "#/components/inputs/nope"},
			want:        `{"$ref": "#/components/inputs/nope"}`,
			wantWarning: `$ref "#/components/inputs/nope"`,
		},
		{
			name:   "non-string ref kept",
			schema: map[string]any{"$ref": int64(1)},
			want:   `{"$ref": 1}`,
		},
		{
			name:        "non-object inputs replaced by an empty object schema",
			schema:      []any{"x"},
			want:        `{"type": "object", "additionalProperties": false}`,
			wantWarning: "not a JSON Schema object",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &model.ArazzoDocument{
				Workflows:  []model.Workflow{{WorkflowID: "wf", InputsSchema: tc.schema}},
				Components: model.Components{Inputs: components},
			}
			tools, warnings := generateTools(t, doc)
			var got, want any
			if err := json.Unmarshal(tools[0]["inputSchema"], &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("inputSchema = %v, want %v", got, want)
			}
			switch {
			case tc.wantWarning == "" && len(warnings) != 0:
				t.Errorf("no warning expected, got %q", warnings)
			case tc.wantWarning != "" && !anyContains(warnings, tc.wantWarning):
				t.Errorf("want a warning containing %q, got %q", tc.wantWarning, warnings)
			}
		})
	}
}

func TestGenerateDoesNotMutateTheModel(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"a": map[string]any{"$ref": "#/components/inputs/a"}}}
	doc := &model.ArazzoDocument{
		Workflows:  []model.Workflow{{WorkflowID: "wf", InputsSchema: schema}},
		Components: model.Components{Inputs: map[string]any{"a": map[string]any{"type": "string"}}},
	}
	if _, _, err := Generate(doc, doc.Workflows); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"properties": map[string]any{"a": map[string]any{"$ref": "#/components/inputs/a"}}}
	if !reflect.DeepEqual(schema, want) {
		t.Errorf("model schema changed to %v", schema)
	}
}

func TestGenerateFailsOnUnencodableValues(t *testing.T) {
	doc := &model.ArazzoDocument{Workflows: []model.Workflow{{WorkflowID: "wf", InputsSchema: map[string]any{"default": math.NaN()}}}}
	if _, _, err := Generate(doc, doc.Workflows); err == nil {
		t.Fatal("want an error for a NaN default")
	}
}

// TestGenerateKeepsRefsInsideValueKeywords checks that a $ref object
// under default, const, enum or examples is an instance value (JSON
// Schema 2020-12 validation and meta-data vocabularies), not a schema.
func TestGenerateKeepsRefsInsideValueKeywords(t *testing.T) {
	components := map[string]any{"address": map[string]any{"type": "string"}}
	ref := func(name string) map[string]any { return map[string]any{"$ref": "#/components/inputs/" + name} }
	cases := []struct {
		name   string
		schema any
		want   string
	}{
		{
			name:   "default",
			schema: map[string]any{"type": "object", "default": ref("address")},
			want:   `{"type": "object", "default": {"$ref": "#/components/inputs/address"}}`,
		},
		{
			name:   "const",
			schema: map[string]any{"type": "object", "const": ref("address")},
			want:   `{"type": "object", "const": {"$ref": "#/components/inputs/address"}}`,
		},
		{
			name:   "enum",
			schema: map[string]any{"type": "object", "enum": []any{ref("address"), "plain"}},
			want:   `{"type": "object", "enum": [{"$ref": "#/components/inputs/address"}, "plain"]}`,
		},
		{
			name:   "examples",
			schema: map[string]any{"type": "object", "examples": []any{ref("address")}},
			want:   `{"type": "object", "examples": [{"$ref": "#/components/inputs/address"}]}`,
		},
		{
			name:   "nested value under a ref-looking key",
			schema: map[string]any{"default": map[string]any{"nested": ref("address"), "list": []any{ref("address")}}},
			want:   `{"default": {"nested": {"$ref": "#/components/inputs/address"}, "list": [{"$ref": "#/components/inputs/address"}]}}`,
		},
		{
			name:   "value keyword inside a property",
			schema: map[string]any{"type": "object", "properties": map[string]any{"p": map[string]any{"type": "object", "default": ref("address")}}},
			want:   `{"type": "object", "properties": {"p": {"type": "object", "default": {"$ref": "#/components/inputs/address"}}}}`,
		},
		{
			name:   "unknown component in a value is not warned about",
			schema: map[string]any{"type": "object", "default": ref("nope"), "const": map[string]any{"$ref": "./elsewhere.json"}},
			want:   `{"type": "object", "default": {"$ref": "#/components/inputs/nope"}, "const": {"$ref": "./elsewhere.json"}}`,
		},
		{
			name:   "property named like a value keyword is still a schema",
			schema: map[string]any{"type": "object", "properties": map[string]any{"default": ref("address"), "enum": ref("address")}},
			want:   `{"type": "object", "properties": {"default": {"type": "string"}, "enum": {"type": "string"}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &model.ArazzoDocument{
				Workflows:  []model.Workflow{{WorkflowID: "wf", InputsSchema: tc.schema}},
				Components: model.Components{Inputs: components},
			}
			tools, warnings := generateTools(t, doc)
			var got, want any
			if err := json.Unmarshal(tools[0]["inputSchema"], &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("inputSchema = %v\nwant %v", got, want)
			}
			if len(warnings) != 0 {
				t.Errorf("a $ref inside a value is data, no warning expected, got %q", warnings)
			}
		})
	}
}
