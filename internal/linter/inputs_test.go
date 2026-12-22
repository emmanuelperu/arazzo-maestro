package linter

import (
	"strings"
	"testing"
)

// inputsDeclarationDoc references REF from a step parameter of a
// workflow whose inputs are INPUTS.
const inputsDeclarationDoc = `
arazzo: "1.1.0"
components:
  inputs:
    order:
      type: object
      properties:
        orderId: { type: string }
    loose:
      type: object
    composed:
      type: object
      properties:
        user: { type: string }
      allOf:
        - properties:
            extra: { type: string }
workflows:
  - workflowId: wf
INPUTS
    steps:
      - stepId: s
        operationId: op
        parameters:
          - name: p
            in: query
            value: REF
`

// The spec puts no MUST on $inputs existence (Workflow inputs is "A JSON
// Schema 2020-12 object representing the input parameters used by this
// workflow"), so an undeclared name is a warning, and only when the
// declared names are known.
func TestSemanticWarnsOnUndeclaredInputs(t *testing.T) {
	const (
		inline      = "    inputs:\n      type: object\n      properties:\n        orderId: { type: string }"
		viaRef      = "    inputs:\n      $ref: '#/components/inputs/order'"
		noProps     = "    inputs:\n      type: object"
		refNoProps  = "    inputs:\n      $ref: '#/components/inputs/loose'"
		refMissing  = "    inputs:\n      $ref: '#/components/inputs/missing'"
		refFile     = "    inputs:\n      $ref: './inputs.json'"
		composed    = "    inputs:\n      type: object\n      properties:\n        user: { type: string }\n      KEYWORD:\n        - properties:\n            extra: { type: string }"
		refSibling  = "    inputs:\n      $ref: '#/components/inputs/order'\n      properties:\n        user: { type: string }"
		refComposed = "    inputs:\n      $ref: '#/components/inputs/composed'"
		withProps   = "    inputs:\n      type: object\n      properties:\n        id: { type: string }\n"
	)
	tests := []struct {
		name, inputs, ref, inputName string
		warn                         bool
	}{
		{"no inputs", "", "$inputs.ghost", "ghost", true},
		{"inline properties without the name", inline, "$inputs.ghost", "ghost", true},
		{"component properties without the name", viaRef, "$inputs.ghost", "ghost", true},
		{"undeclared name with a JSON pointer", inline, "$inputs.ghost#/a", "ghost", true},
		{"embedded in a string", inline, "'id-{$inputs.ghost}'", "ghost", true},
		{"inline declared", inline, "$inputs.orderId", "orderId", false},
		{"component declared", viaRef, "$inputs.orderId", "orderId", false},
		{"declared name with a JSON pointer", viaRef, "$inputs.orderId#/a", "orderId", false},
		{"schema without properties", noProps, "$inputs.ghost", "ghost", false},
		{"component without properties", refNoProps, "$inputs.ghost", "ghost", false},
		{"unresolvable component", refMissing, "$inputs.ghost", "ghost", false},
		{"external schema", refFile, "$inputs.ghost", "ghost", false},
		// Names declared through composition or a sibling $ref cannot be
		// listed from properties alone, so nothing is checked.
		{"allOf next to properties", strings.Replace(composed, "KEYWORD", "allOf", 1), "$inputs.extra", "extra", false},
		{"oneOf next to properties", strings.Replace(composed, "KEYWORD", "oneOf", 1), "$inputs.extra", "extra", false},
		{"anyOf next to properties", strings.Replace(composed, "KEYWORD", "anyOf", 1), "$inputs.extra", "extra", false},
		{"$ref next to properties", refSibling, "$inputs.extra", "extra", false},
		{"component with allOf", refComposed, "$inputs.extra", "extra", false},
		{"patternProperties next to properties", withProps + "      patternProperties:\n        '^x-': {}", "$inputs.x-trace", "x-trace", false},
		{"dependentSchemas next to properties", withProps + "      dependentSchemas:\n        id:\n          properties:\n            extra: { type: string }", "$inputs.extra", "extra", false},
		{"if/then next to properties", withProps + "      if:\n        required: [id]\n      then:\n        properties:\n          extra: { type: string }", "$inputs.extra", "extra", false},
		{"dotted name under a declared input", inline, "$inputs.orderId.x", "orderId", false},
		{"dotted name under an undeclared input", inline, "$inputs.ghost.x", "ghost", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.NewReplacer("INPUTS\n", tt.inputs+"\n", "REF", tt.ref).Replace(inputsDeclarationDoc)
			issues := lintSemantic(mustParse(t, src))
			if errs := findingsAt(issues, SeverityError, "", tt.inputName); len(errs) != 0 {
				t.Errorf("an undeclared input is a warning, not an error: %v", errs)
			}
			warnings := findingsAt(issues, SeverityWarning, "workflows[wf].steps[s].parameters", tt.inputName)
			if tt.warn && len(warnings) == 0 {
				t.Errorf("want a warning naming input %q, got %v", tt.inputName, issues)
			}
			if !tt.warn && len(warnings) != 0 {
				t.Errorf("want no warning on input %q, got %v", tt.inputName, warnings)
			}
		})
	}
}

// inputsLocationDoc declares orderId only; each case adds a $inputs.ghost
// reference where the linter already walks $steps references.
const inputsLocationDoc = `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    inputs:
      type: object
      properties:
        orderId: { type: string }
    steps:
      - stepId: s
        operationId: op
        successCriteria:
          - condition: $statusCode == 200
        outputs:
          id: $response.body#/id
`

func TestSemanticWarnsOnUndeclaredInputsEverywhere(t *testing.T) {
	tests := []struct {
		name, from, to, path string
	}{
		{"workflow parameter", "    steps:\n",
			"    parameters:\n      - name: p\n        in: query\n        value: $inputs.ghost\n    steps:\n",
			"workflows[wf].parameters"},
		{"step parameter", "        successCriteria:\n",
			"        parameters:\n          - name: p\n            in: query\n            value: $inputs.ghost\n        successCriteria:\n",
			"workflows[wf].steps[s].parameters"},
		{"requestBody payload", "        successCriteria:\n",
			"        requestBody:\n          contentType: application/json\n          payload:\n            order:\n              id: $inputs.ghost\n        successCriteria:\n",
			"workflows[wf].steps[s].requestBody"},
		{"requestBody replacement", "        successCriteria:\n",
			"        requestBody:\n          contentType: application/json\n          payload: { id: 0 }\n          replacements:\n            - target: /id\n              value: $inputs.ghost\n        successCriteria:\n",
			"workflows[wf].steps[s].requestBody"},
		{"successCriteria", "$statusCode == 200", "$inputs.ghost == 1",
			"workflows[wf].steps[s].successCriteria"},
		{"step output", "id: $response.body#/id", "id: $inputs.ghost",
			"workflows[wf].steps[s].outputs"},
		{"workflow output", "          id: $response.body#/id\n",
			"          id: $response.body#/id\n    outputs:\n      id: $inputs.ghost\n",
			"workflows[wf].outputs"},
		{"action criteria", "        outputs:\n",
			"        onSuccess:\n          - name: done\n            type: end\n            criteria:\n              - condition: $inputs.ghost == 1\n        outputs:\n",
			"workflows[wf].steps[s].onSuccess"},
		{"action parameter", "        outputs:\n",
			"        onSuccess:\n          - name: again\n            type: goto\n            workflowId: wf\n            parameters:\n              - name: orderId\n                value: $inputs.ghost\n        outputs:\n",
			"workflows[wf].steps[s].onSuccess"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(inputsLocationDoc, tt.from) {
				t.Fatalf("fixture has no %q", tt.from)
			}
			issues := lintSemantic(mustParse(t, strings.Replace(inputsLocationDoc, tt.from, tt.to, 1)))
			if found := findingsAt(issues, SeverityWarning, tt.path, "ghost"); len(found) == 0 {
				t.Errorf("want a warning under %s naming input %q, got %v", tt.path, "ghost", issues)
			}
		})
	}
	t.Run("declared names only", func(t *testing.T) {
		src := strings.Replace(inputsLocationDoc, "$statusCode == 200", "$inputs.orderId == 1", 1)
		for _, issue := range lintSemantic(mustParse(t, src)) {
			t.Errorf("unexpected finding: %s", issue)
		}
	})
}
