package linter

import (
	"strings"
	"testing"
)

// findingsAt returns the issues of the given severity whose path starts
// with pathPrefix and whose message contains msg ("" matches any message).
func findingsAt(issues []Issue, severity Severity, pathPrefix, msg string) []Issue {
	var found []Issue
	for _, i := range issues {
		if i.Severity == severity && strings.HasPrefix(i.Path, pathPrefix) && strings.Contains(i.Message, msg) {
			found = append(found, i)
		}
	}
	return found
}

// actionParamsDoc places the same action parameter list (PARAMS, a YAML
// flow sequence) on a step onSuccess, a step onFailure, a workflow
// successActions and a workflow failureActions entry.
const actionParamsDoc = `
arazzo: "1.1.0"
components:
  parameters:
    known: { name: known, value: 1 }
    token: { name: token, in: header, value: t }
workflows:
  - workflowId: wf
    successActions:
      - name: wf-success
        type: goto
        workflowId: target
        parameters: PARAMS
    failureActions:
      - name: wf-failure
        type: goto
        workflowId: target
        parameters: PARAMS
    steps:
      - stepId: s
        operationId: op
        onSuccess:
          - name: step-success
            type: goto
            workflowId: target
            parameters: PARAMS
        onFailure:
          - name: step-failure
            type: goto
            workflowId: target
            parameters: PARAMS
  - workflowId: target
    steps:
      - stepId: t
        operationId: op
`

var actionPaths = []string{
	"workflows[wf].successActions[wf-success]",
	"workflows[wf].failureActions[wf-failure]",
	"workflows[wf].steps[s].onSuccess[step-success]",
	"workflows[wf].steps[s].onFailure[step-failure]",
}

// Spec 1.1.0, Success/Failure Action Object, parameters: "If a Reusable
// Object is provided, it MUST link to a parameter defined in the
// components/parameters of the current Arazzo document. The list MUST
// NOT include duplicate parameters. The in field MUST NOT be used."
func TestSemanticValidatesActionParameters(t *testing.T) {
	tests := []struct {
		name, params, want string
	}{
		{"reference to a missing component", "[{reference: $components.parameters.ghost}]", `component "ghost" does not exist in components.parameters`},
		{"duplicate name", "[{name: id, value: 1}, {name: id, value: 2}]", `duplicate parameter "id"`},
		{"duplicate through a resolved reference", "[{reference: $components.parameters.known}, {name: known, value: 2}]", "duplicate"},
		{"in field used", "[{name: id, in: query, value: 1}]", "must not use the in field"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := lintSemantic(mustParse(t, strings.ReplaceAll(actionParamsDoc, "PARAMS", tt.params)))
			for _, path := range actionPaths {
				if found := findingsAt(issues, SeverityError, path+".parameters", tt.want); len(found) == 0 {
					t.Errorf("want an error under %s.parameters containing %q, got %v", path, tt.want, issues)
				}
				// Action parameters have no in, so the message must not print an empty one.
				if found := findingsAt(issues, SeverityError, path+".parameters", `(in: "")`); len(found) != 0 {
					t.Errorf("action parameter message prints an empty in: %v", found)
				}
			}
		})
	}
	// A shared component may serve steps and actions: its in was not
	// written on the action, so it is only worth a warning.
	t.Run("reference to a component carrying in", func(t *testing.T) {
		issues := lintSemantic(mustParse(t, strings.ReplaceAll(actionParamsDoc, "PARAMS", "[{reference: $components.parameters.token}]")))
		for _, issue := range issues {
			if issue.Severity == SeverityError {
				t.Errorf("unexpected error: %s", issue)
			}
		}
		for _, path := range actionPaths {
			var named []Issue
			for _, w := range findingsAt(issues, SeverityWarning, path+".parameters", "token") {
				if strings.Contains(w.Message, "component") {
					named = append(named, w)
				}
			}
			if len(named) == 0 {
				t.Errorf("want a warning under %s.parameters naming component token, got %v", path, issues)
			}
		}
	})
	t.Run("valid parameters", func(t *testing.T) {
		issues := lintSemantic(mustParse(t, strings.ReplaceAll(actionParamsDoc, "PARAMS",
			"[{name: id, value: 1}, {name: Id, value: 2}, {reference: $components.parameters.known}]")))
		for _, issue := range issues {
			t.Errorf("unexpected finding: %s", issue)
		}
	})
}

// parametersDoc has a workflow-level and a step-level parameter list.
const parametersDoc = `
arazzo: "1.1.0"
components:
  parameters:
    known: { name: known, in: query, value: 1 }
workflows:
  - workflowId: wf
    parameters: WF_PARAMS
    steps:
      - stepId: s
        operationId: op
        parameters: STEP_PARAMS
`

// Spec 1.1.0, Workflow and Step parameters: "The list MUST NOT include
// duplicate parameters"; Parameter Object: "A unique parameter is
// defined by the combination of a name and in fields", header names
// being case-insensitive per RFC 9110. A step parameter overriding a
// workflow one is allowed: "the new definition will override it".
func TestSemanticRejectsDuplicateParameters(t *testing.T) {
	tests := []struct {
		name, wfParams, stepParams string
		wantPath                   string // "" means no finding at all
	}{
		{"step, same name and in", "[]", "[{name: id, in: query, value: 1}, {name: id, in: query, value: 2}]", "workflows[wf].steps[s].parameters"},
		{"step, header names differing by case", "[]", "[{name: X-Id, in: header, value: 1}, {name: x-id, in: header, value: 2}]", "workflows[wf].steps[s].parameters"},
		{"step, duplicate through a resolved reference", "[]", "[{reference: $components.parameters.known}, {name: known, in: query, value: 2}]", "workflows[wf].steps[s].parameters"},
		{"workflow, same name and in", "[{name: id, in: path, value: 1}, {name: id, in: path, value: 2}]", "[]", "workflows[wf].parameters"},
		{"workflow, header names differing by case", "[{name: X-Id, in: header, value: 1}, {name: X-ID, in: header, value: 2}]", "[]", "workflows[wf].parameters"},
		{"step, same name in another location", "[]", "[{name: id, in: query, value: 1}, {name: id, in: header, value: 2}]", ""},
		{"step, query names differing by case", "[]", "[{name: Id, in: query, value: 1}, {name: id, in: query, value: 2}]", ""},
		{"step overrides a workflow parameter", "[{name: id, in: query, value: 1}]", "[{name: id, in: query, value: 2}]", ""},
		{"step header differing by case from a workflow header", "[{name: X-Id, in: header, value: 1}]", "[{name: x-id, in: header, value: 2}]", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.NewReplacer("WF_PARAMS", tt.wfParams, "STEP_PARAMS", tt.stepParams).Replace(parametersDoc)
			issues := lintSemantic(mustParse(t, src))
			if tt.wantPath == "" {
				for _, issue := range issues {
					t.Errorf("unexpected finding: %s", issue)
				}
				return
			}
			want := "duplicate"
			if strings.Contains(tt.name, "header") {
				want = `(in: "header")`
			}
			if found := findingsAt(issues, SeverityError, tt.wantPath, want); len(found) == 0 {
				t.Errorf("want a duplicate-parameter error under %s containing %q, got %v", tt.wantPath, want, issues)
			}
		})
	}
}
