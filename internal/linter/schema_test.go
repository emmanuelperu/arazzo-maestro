package linter

import (
	"fmt"
	"strings"
	"testing"
	"time"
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

func TestSchemaAcceptsMinimalDoc(t *testing.T) {
	issues := lintSchema([]byte(minimalValidDoc))
	if len(issues) > 0 {
		t.Errorf("expected no schema issues on minimal valid doc, got %v", issues)
	}
}

func TestSchemaReadsTimestampsAndNonStringKeysAsJSON(t *testing.T) {
	tests := map[string]string{
		"date version": strings.Replace(minimalValidDoc, `version: "1.0.0"`, "version: 2026-05-01", 1),
		"timestamp and int keys in payload": strings.Replace(minimalValidDoc, "operationId: ping",
			"operationId: ping\n        requestBody:\n          payload: { at: 2026-05-01T10:00:00Z, codes: { 200: ok, true: yes, 1.5: x } }", 1),
	}
	for name, doc := range tests {
		t.Run(name, func(t *testing.T) {
			for _, issue := range lintSchema([]byte(doc)) {
				t.Errorf("unexpected schema issue: %s", issue)
			}
		})
	}
	if v := toJSONTypes(map[string]any{"d": mustTime(t, "2026-05-01T00:00:00Z"), "ts": mustTime(t, "2026-05-01T10:00:00+02:00")}); fmt.Sprint(v) != "map[d:2026-05-01 ts:2026-05-01T10:00:00+02:00]" {
		t.Errorf("toJSONTypes = %v", v)
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// minimalValid11Doc is minimalValidDoc declared as Arazzo 1.1.
var minimalValid11Doc = strings.Replace(minimalValidDoc, `arazzo: "1.0.1"`, `arazzo: "1.1.0"`, 1)

func TestSchemaAccepts11Doc(t *testing.T) {
	for _, issue := range lintSchema([]byte(minimalValid11Doc)) {
		t.Errorf("unexpected schema issue: %s", issue)
	}
}

// with11 rewrites minimalValid11Doc, replacing from with to once.
func with11(from, to string) string {
	return strings.Replace(minimalValid11Doc, from, to, 1)
}

func TestSchemaAccepts11StructuralFeatures(t *testing.T) {
	// Each document is valid Arazzo 1.1 and must lint clean against the
	// embedded official 1.1 schema plus its overrides.
	tests := []struct {
		name string
		doc  string
	}{
		{"$self at root", with11(`arazzo: "1.1.0"`, "arazzo: \"1.1.0\"\n$self: https://example.com/checkout.arazzo.yaml")},
		{"asyncapi source description", with11("type: openapi", "type: asyncapi")},
		{"querystring parameter location", with11("operationId: ping",
			"operationId: ping\n        parameters:\n          - name: q\n            in: querystring\n            value: \"a=1&b=2\"")},
		{"asyncapi step", strings.Replace(with11("type: openapi", "type: asyncapi"), "operationId: ping",
			"channelPath: '{$sourceDescriptions.api.url}#/channels/orders'\n        action: receive\n        correlationId: $inputs.id\n        timeout: 5000", 1)},
		{"step dependsOn, local and qualified", with11("operationId: ping",
			"operationId: ping\n        dependsOn:\n          - other\n          - $workflows.w.steps.s")},
		{"nested jsonpath rfc9535 expression type", with11("- condition: $statusCode == 200",
			"- condition: $.status\n            context: $response.body\n            type:\n              type: jsonpath\n              version: rfc9535")},
		{"nested jsonpointer expression type", with11("- condition: $statusCode == 200",
			"- condition: /status\n            context: $response.body\n            type:\n              type: jsonpointer\n              version: rfc6901")},
		// Overrides of upstream schema gaps (OAI/Arazzo-Specification#559, #612).
		{"object parameter value", with11("operationId: ping",
			"operationId: ping\n        parameters:\n          - name: filter\n            in: query\n            value:\n              status: open")},
		{"selector parameter value", with11("operationId: ping",
			"operationId: ping\n        parameters:\n          - name: id\n            in: query\n            value:\n              context: $response.body\n              selector: $.id\n              type: jsonpath")},
		{"number replacement value", with11("operationId: ping",
			"operationId: ping\n        requestBody:\n          contentType: application/json\n          payload:\n            count: 0\n          replacements:\n            - target: /count\n              value: 42")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, issue := range lintSchema([]byte(tt.doc)) {
				t.Errorf("unexpected schema issue: %s", issue)
			}
		})
	}
}

func TestSchemaRejectsInvalidDocsPerVersion(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want string
	}{
		// A 1.0 document is checked against the unmodified 1.0 schema.
		{"1.1 field in a 1.0 doc", strings.Replace(minimalValidDoc, `arazzo: "1.0.1"`,
			"arazzo: \"1.0.1\"\n$self: https://example.com/a.arazzo.yaml", 1), "not allowed"},
		{"unsupported version", strings.Replace(minimalValidDoc, `arazzo: "1.0.1"`, `arazzo: "1.2.0"`, 1), "does not match"},
		{"unknown root key", with11(`arazzo: "1.1.0"`, "arazzo: \"1.1.0\"\n$selff: typo"), "not allowed"},
		{"bogus jsonpointer version", with11("- condition: $statusCode == 200",
			"- condition: /status\n            context: $response.body\n            type:\n              type: jsonpointer\n              version: rfc0000"), "value must be"},
		// Spec 1.1 Expression Type Object: version is REQUIRED.
		{"expression type without version", with11("- condition: $statusCode == 200",
			"- condition: $.status\n            context: $response.body\n            type:\n              type: jsonpath"), "missing required field 'version'"},
		// 1.1 has no criterion-level version field (it lives in the
		// Expression Type Object), unlike the 1.0 schema's flat form.
		{"flat criterion version", with11("- condition: $statusCode == 200",
			"- condition: $.status\n            context: $response.body\n            type: jsonpath\n            version: rfc9535"), "not allowed"},
		// Guards the RE2 rewrite of the local-stepId pattern.
		{"dependsOn runtime expression of no known form", with11("operationId: ping",
			"operationId: ping\n        dependsOn:\n          - $steps.other"), "does not match expected pattern"},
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
