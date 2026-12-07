package payload

import (
	"reflect"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func TestApplySetsValues(t *testing.T) {
	tests := []struct {
		name  string
		root  any
		repls []model.Replacement
		want  any
		unres []string
	}{
		{
			name:  "object key",
			root:  map[string]any{"a": 1, "b": 2},
			repls: []model.Replacement{{Target: "/a", Value: 9}},
			want:  map[string]any{"a": 9, "b": 2},
		},
		{
			name:  "nested key",
			root:  map[string]any{"a": map[string]any{"b": 1}},
			repls: []model.Replacement{{Target: "/a/b", Value: "x"}},
			want:  map[string]any{"a": map[string]any{"b": "x"}},
		},
		{
			name:  "array index",
			root:  map[string]any{"items": []any{10, 20, 30}},
			repls: []model.Replacement{{Target: "/items/1", Value: 99}},
			want:  map[string]any{"items": []any{10, 99, 30}},
		},
		{
			name:  "add absent key",
			root:  map[string]any{"a": 1},
			repls: []model.Replacement{{Target: "/b", Value: 2}},
			want:  map[string]any{"a": 1, "b": 2},
		},
		{
			name:  "whole document",
			root:  map[string]any{"a": 1},
			repls: []model.Replacement{{Target: "", Value: "replaced"}},
			want:  "replaced",
		},
		{
			name:  "unresolved missing parent",
			root:  map[string]any{"a": 1},
			repls: []model.Replacement{{Target: "/missing/x", Value: 1}},
			want:  map[string]any{"a": 1},
			unres: []string{"/missing/x"},
		},
		{
			name:  "unresolved out-of-range index",
			root:  map[string]any{"items": []any{1}},
			repls: []model.Replacement{{Target: "/items/5", Value: 1}},
			want:  map[string]any{"items": []any{1}},
			unres: []string{"/items/5"},
		},
		{
			name:  "explicit jsonpointer target applied",
			root:  map[string]any{"a": 1},
			repls: []model.Replacement{{Target: "/a", TargetSelectorType: "jsonpointer", Value: 2}},
			want:  map[string]any{"a": 2},
		},
		{
			name: "jsonpath and xpath targets skipped, not misread as pointers",
			root: map[string]any{"a": 1, "$.a": 1},
			repls: []model.Replacement{
				{Target: "", TargetSelectorType: "jsonpath", Value: "whole"},
				{Target: "/a", TargetSelectorType: "xpath", Value: 3},
				{Target: "/a", Value: 4},
			},
			want: map[string]any{"a": 4, "$.a": 1},
		},
		{
			name:  "only non-pointer targets leave a JSON string payload untouched",
			root:  `{ "b": 1,  "a": 2 }`,
			repls: []model.Replacement{{Target: "$.a", TargetSelectorType: "jsonpath", Value: 3}},
			want:  `{ "b": 1,  "a": 2 }`,
		},
		{
			name:  "dash appends to an array",
			root:  map[string]any{"items": []any{1}},
			repls: []model.Replacement{{Target: "/items/-", Value: 2}},
			want:  map[string]any{"items": []any{1, 2}},
		},
		{
			name:  "dash appends to a root array",
			root:  []any{1},
			repls: []model.Replacement{{Target: "/-", Value: 2}},
			want:  []any{1, 2},
		},
		{
			name:  "dash mid-pointer is unresolved",
			root:  map[string]any{"items": []any{map[string]any{"a": 1}}},
			repls: []model.Replacement{{Target: "/items/-/a", Value: 2}},
			want:  map[string]any{"items": []any{map[string]any{"a": 1}}},
			unres: []string{"/items/-/a"},
		},
		{
			name:  "valid escapes",
			root:  map[string]any{"a/b": 1, "c~d": 1},
			repls: []model.Replacement{{Target: "/a~1b", Value: 2}, {Target: "/c~0d", Value: 3}},
			want:  map[string]any{"a/b": 2, "c~d": 3},
		},
		{
			name:  "invalid escapes are unresolved",
			root:  map[string]any{"a": 1},
			repls: []model.Replacement{{Target: "/a~2", Value: 2}, {Target: "/a~", Value: 2}, {Target: "/~x", Value: 2}},
			want:  map[string]any{"a": 1},
			unres: []string{"/a~2", "/a~", "/~x"},
		},
		{
			name:  "JSON object string",
			root:  `{"order": {"petId": 0, "qty": 12345678901234567890, "note": "<a&b>"}}`,
			repls: []model.Replacement{{Target: "/order/petId", Value: "{$inputs.petId}"}},
			want:  `{"order":{"note":"<a&b>","petId":"{$inputs.petId}","qty":12345678901234567890}}`,
		},
		{
			name:  "JSON array string with append",
			root:  `[1, 2]`,
			repls: []model.Replacement{{Target: "/-", Value: 3}},
			want:  `[1,2,3]`,
		},
		{
			name:  "JSON string with an unresolved target keeps the text",
			root:  `{"a": 1}`,
			repls: []model.Replacement{{Target: "/missing/x", Value: 2}},
			want:  `{"a":1}`,
			unres: []string{"/missing/x"},
		},
		{
			name:  "JSON string with an unencodable value keeps the text",
			root:  `{"a": 1}`,
			repls: []model.Replacement{{Target: "/a", Value: map[any]any{1: 2}}},
			want:  `{"a": 1}`,
			unres: []string{"/a"},
		},
		{
			name:  "non-JSON string is unresolved",
			root:  `<order><petId>0</petId></order>`,
			repls: []model.Replacement{{Target: "/order", Value: 2}},
			want:  `<order><petId>0</petId></order>`,
			unres: []string{"/order"},
		},
		{
			name:  "JSON scalar string is unresolved",
			root:  `"text"`,
			repls: []model.Replacement{{Target: "/a", Value: 2}},
			want:  `"text"`,
			unres: []string{"/a"},
		},
		{
			name:  "JSON text with trailing garbage is unresolved",
			root:  `{"a": 1}}`,
			repls: []model.Replacement{{Target: "/a", Value: 2}},
			want:  `{"a": 1}}`,
			unres: []string{"/a"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, unres := Apply(tt.root, tt.repls)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Apply() = %#v, want %#v", got, tt.want)
			}
			if !reflect.DeepEqual(unres, tt.unres) {
				t.Errorf("unresolved = %#v, want %#v", unres, tt.unres)
			}
		})
	}
}

func TestApplyDoesNotMutateInput(t *testing.T) {
	root := map[string]any{"a": map[string]any{"b": 1}}
	_, _ = Apply(root, []model.Replacement{{Target: "/a/b", Value: 2}})
	inner := root["a"].(map[string]any)
	if inner["b"] != 1 {
		t.Errorf("input mutated: a.b = %v, want 1", inner["b"])
	}
}

func TestApplyRejectsNonCanonicalIndex(t *testing.T) {
	for _, target := range []string{"/items/01", "/items/+1"} {
		root := map[string]any{"items": []any{10, 20, 30}}
		got, unres := Apply(root, []model.Replacement{{Target: target, Value: 99}})
		if len(unres) != 1 || unres[0] != target {
			t.Errorf("target %q: unresolved = %v, want [%q]", target, unres, target)
		}
		items := got.(map[string]any)["items"].([]any)
		if items[1] != 20 {
			t.Errorf("target %q: items[1] = %v, want 20 (unchanged)", target, items[1])
		}
	}
}
