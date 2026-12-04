package linter

import (
	"strings"
	"testing"
)

// minimalValidDoc is the smallest Arazzo document that satisfies the
// JSON Schema (arazzo + info + sourceDescriptions + workflows, with
// required sub-fields).
const minimalValidDoc = `
arazzo: "1.0.1"
info:
  title: Minimal
  version: "1.0.0"
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: only
    steps:
      - stepId: ping
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`

const minimalValid11Doc = `
arazzo: "1.1.0"
info:
  title: Minimal
  version: "1.0.0"
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: only
    steps:
      - stepId: ping
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`

func TestSchemaAcceptsMinimalDoc(t *testing.T) {
	issues := lintSchema([]byte(minimalValidDoc))
	if len(issues) > 0 {
		t.Errorf("expected no schema issues on minimal valid 1.0 doc, got %v", issues)
	}
}

func TestSchemaAccepts11Version(t *testing.T) {
	issues := lintSchema([]byte(minimalValid11Doc))
	if len(issues) > 0 {
		t.Errorf("expected no schema issues on minimal valid 1.1 doc, got %v", issues)
	}
}

func TestSchemaAccepts11StructuralFeatures(t *testing.T) {
	tests := []struct {
		name string
		doc  string
	}{
		{
			name: "$self at root",
			doc: strings.Replace(minimalValid11Doc, `arazzo: "1.1.0"`,
				"arazzo: \"1.1.0\"\n$self: https://example.com/checkout.arazzo.yaml", 1),
		},
		{
			name: "asyncapi source description",
			doc: strings.Replace(minimalValid11Doc, "type: openapi",
				"type: asyncapi", 1),
		},
		{
			name: "querystring parameter location",
			doc: strings.Replace(minimalValid11Doc, "operationId: ping",
				"operationId: ping\n        parameters:\n          - name: q\n            in: querystring\n            value: \"a=1&b=2\"", 1),
		},
		{
			name: "parameter object value (OAI #559)",
			doc: strings.Replace(minimalValid11Doc, "operationId: ping",
				"operationId: ping\n        parameters:\n          - name: filter\n            in: query\n            value:\n              status: open", 1),
		},
		{
			name: "parameter selector object value",
			doc: strings.Replace(minimalValid11Doc, "operationId: ping",
				"operationId: ping\n        parameters:\n          - name: id\n            in: query\n            value:\n              context: $response.body\n              selector: $.id\n              type: jsonpath", 1),
		},
		{
			name: "payload replacement literal value (OAI #612)",
			doc: strings.Replace(minimalValid11Doc, "operationId: ping",
				"operationId: ping\n        requestBody:\n          contentType: application/json\n          payload:\n            count: 0\n          replacements:\n            - target: /count\n              value: 42", 1),
		},
		{
			name: "channelPath step with async fields",
			doc: strings.Replace(minimalValid11Doc, "operationId: ping",
				"channelPath: '{$sourceDescriptions.api.url}#/channels/orders'\n        action: receive\n        correlationId: $inputs.id\n        timeout: 5000\n        dependsOn:\n          - other", 1),
		},
		{
			name: "jsonpath rfc9535 expression type object",
			doc: strings.Replace(minimalValid11Doc, "- condition: $statusCode == 200",
				"- condition: $.status\n            context: $response.body\n            type:\n              type: jsonpath\n              version: rfc9535", 1),
		},
		{
			name: "jsonpointer expression type object",
			doc: strings.Replace(minimalValid11Doc, "- condition: $statusCode == 200",
				"- condition: /status\n            context: $response.body\n            type:\n              type: jsonpointer\n              version: rfc6901", 1),
		},
		{
			name: "expression type object without version (OAI #558)",
			doc: strings.Replace(minimalValid11Doc, "- condition: $statusCode == 200",
				"- condition: $.status\n            context: $response.body\n            type:\n              type: jsonpath", 1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, issue := range lintSchema([]byte(tt.doc)) {
				t.Errorf("unexpected schema issue: %s", issue)
			}
		})
	}
}

func TestSchemaSelects10For10Doc(t *testing.T) {
	// A 1.0.1 document must validate against the unmodified 1.0 schema
	// and therefore reject 1.1-only root fields like $self.
	doc := strings.Replace(minimalValidDoc, `arazzo: "1.0.1"`,
		"arazzo: \"1.0.1\"\n$self: https://example.com/checkout.arazzo.yaml", 1)
	issues := lintSchema([]byte(doc))
	if !containsMessage(issues, "not allowed") {
		t.Errorf("expected 1.0 schema to reject $self, got %v", issues)
	}
}

func TestSchemaStillRejectsInvalid11Lookalikes(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{
			name: "unknown root key",
			doc: strings.Replace(minimalValid11Doc, `arazzo: "1.1.0"`,
				"arazzo: \"1.1.0\"\n$selff: typo", 1),
			want: "not allowed",
		},
		{
			name: "bogus jsonpointer version",
			doc: strings.Replace(minimalValid11Doc, "- condition: $statusCode == 200",
				"- condition: /status\n            context: $response.body\n            type:\n              type: jsonpointer\n              version: rfc0000", 1),
			want: "value must be",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := lintSchema([]byte(tt.doc))
			if !containsMessage(issues, tt.want) {
				t.Errorf("expected issue containing %q, got %v", tt.want, issues)
			}
		})
	}
}

func TestSchemaRejectsMissingRequiredField(t *testing.T) {
	// Omit the top-level `info`.
	src := `
arazzo: "1.0.1"
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: only
    steps:
      - stepId: ping
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`
	issues := lintSchema([]byte(src))
	if !containsMessage(issues, "info") {
		t.Errorf("expected missing-info issue, got %v", issues)
	}
}

func TestSchemaRejectsWrongType(t *testing.T) {
	// `workflows` should be an array; pass a string instead.
	src := `
arazzo: "1.0.1"
info:
  title: x
  version: "1.0.0"
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows: "not-an-array"
`
	issues := lintSchema([]byte(src))
	if !containsMessage(issues, "expected array") {
		t.Errorf("expected type-mismatch issue, got %v", issues)
	}
}

func TestSchemaRejectsBadVersionPattern(t *testing.T) {
	doc := strings.Replace(minimalValidDoc, `arazzo: "1.0.1"`, `arazzo: "2.0.0"`, 1)
	issues := lintSchema([]byte(doc))
	if !containsMessage(issues, "pattern") {
		t.Errorf("expected version-pattern issue, got %v", issues)
	}
}

func TestSchemaJSONPointerToHumanPath(t *testing.T) {
	cases := []struct{ ptr, want string }{
		{"", "<root>"},
		{"/workflows/0/steps/2/operationId", "workflows[0].steps[2].operationId"},
		{"/info/title", "info.title"},
		{"/paths/~1products/get", "paths./products.get"},
	}
	for _, c := range cases {
		if got := jsonPointerToPath(c.ptr); got != c.want {
			t.Errorf("jsonPointerToPath(%q) = %q, want %q", c.ptr, got, c.want)
		}
	}
}
