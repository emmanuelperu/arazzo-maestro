package linter

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

// TestLintFileCleanExample is the end-to-end happy path: shop.arazzo.yaml
// (which references openapi.yaml in the same dir) should produce zero
// findings through all three passes.
func TestLintFileCleanExample(t *testing.T) {
	issues, err := LintFile(t.Context(), filepath.Join("..", "..", "examples", "shop.arazzo.yaml"), oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatalf("LintFile: %v", err)
	}
	for _, issue := range issues {
		t.Errorf("unexpected finding: %s", issue)
	}
}

// The semantic-rule tests below isolate `lintSemantic` so we don't
// have to ship full Arazzo documents that pass the JSON Schema for
// every micro-rule.

func TestSemanticDetectsDuplicateWorkflowID(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: same
    steps:
      - stepId: a
  - workflowId: same
    steps:
      - stepId: b
`
	doc, err := parser.ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	issues := lintSemantic(doc)
	if !containsMessage(issues, "duplicate workflowId") {
		t.Errorf("expected duplicate workflowId issue, got %v", issues)
	}
}

func TestSemanticDetectsDuplicateStepID(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: x
      - stepId: x
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, "duplicate stepId") {
		t.Errorf("expected duplicate stepId issue, got %v", issues)
	}
}

func TestSemanticDetectsUnknownStepReference(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        outputs:
          token: $response.body#/token
    outputs:
      tok: $steps.ghost.outputs.token
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `step "ghost" does not exist`) {
		t.Errorf("expected unknown-step issue, got %v", issues)
	}
}

func TestSemanticDetectsUnknownOutputReference(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        outputs:
          token: $response.body#/token
    outputs:
      tok: $steps.a.outputs.nope
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `does not declare output "nope"`) {
		t.Errorf("expected missing-output issue, got %v", issues)
	}
}

func TestSemanticDetectsForwardReferenceBetweenSteps(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        parameters:
          - name: from-later
            in: query
            value: $steps.b.outputs.token
      - stepId: b
        outputs:
          token: $response.body#/token
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, "is not declared before") {
		t.Errorf("expected forward-reference issue, got %v", issues)
	}
}

func TestSemanticDetectsDanglingActionStepTarget(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onSuccess:
          - name: go-confirm
            type: goto
            stepId: ghost
        onFailure:
          - name: retry-other
            type: retry
            stepId: phantom
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `target step "ghost" does not exist`) {
		t.Errorf("expected dangling onSuccess goto issue, got %v", issues)
	}
	if !containsMessage(issues, `target step "phantom" does not exist`) {
		t.Errorf("expected dangling onFailure retry issue, got %v", issues)
	}
}

func TestSemanticDetectsDanglingActionWorkflowTarget(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onFailure:
          - name: go-cleanup
            type: goto
            workflowId: missing-workflow
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `target workflow "missing-workflow" does not exist`) {
		t.Errorf("expected dangling workflow target issue, got %v", issues)
	}
}

func TestSemanticValidatesSourceDescriptionWorkflowTarget(t *testing.T) {
	src := `
arazzo: "1.1.0"
sourceDescriptions:
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onSuccess:
          - name: known-source
            type: goto
            workflowId: $sourceDescriptions.other.cleanup
          - name: unknown-source
            type: goto
            workflowId: $sourceDescriptions.ghost.cleanup
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `source description "ghost" does not exist`) {
		t.Errorf("expected unknown source-description issue, got %v", issues)
	}
	if containsMessage(issues, `source description "other"`) {
		t.Errorf("known source description must not be flagged, got %v", issues)
	}
}

func TestSemanticDetectsForwardReferenceInActionCriteria(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        onFailure:
          - name: retry-on-flag
            type: retry
            criteria:
              - condition: $steps.b.outputs.flag == "yes"
      - stepId: b
        outputs:
          flag: $response.body#/flag
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, "is not declared before") {
		t.Errorf("expected forward-reference issue in action criteria, got %v", issues)
	}
}

func TestSemanticAllowsCurrentStepRefInActionCriteria(t *testing.T) {
	// Action criteria evaluate after the step has run, so referencing
	// the step's own outputs is legal; only later steps are out of
	// reach.
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        outputs:
          status: $response.body#/status
        onFailure:
          - name: retry-pending
            type: retry
            criteria:
              - condition: $steps.pay.outputs.status == "pending"
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	for _, i := range issues {
		t.Errorf("unexpected issue: %s", i)
	}
}

func TestSemanticDetectsMalformedSourceDescriptionWorkflowRef(t *testing.T) {
	src := `
arazzo: "1.1.0"
sourceDescriptions:
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onSuccess:
          - name: no-target
            type: goto
            workflowId: $sourceDescriptions.other
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, "malformed workflowId reference") {
		t.Errorf("expected malformed-reference issue, got %v", issues)
	}
}

func TestSemanticWarnsOnIrrelevantActionTarget(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onSuccess:
          - name: stop
            type: end
            stepId: pay
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `stepId has no effect when type is "end"`) {
		t.Errorf("expected no-effect warning, got %v", issues)
	}
}

func TestSemanticAcceptsValidActionTargets(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        outputs:
          flag: $response.body#/flag
      - stepId: pay
        onSuccess:
          - name: go-back
            type: goto
            stepId: a
        onFailure:
          - name: retry-on-flag
            type: retry
            criteria:
              - condition: $steps.a.outputs.flag == "yes"
  - workflowId: cleanup
    steps:
      - stepId: c
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	for _, i := range issues {
		t.Errorf("unexpected issue: %s", i)
	}
}

func TestIssueString(t *testing.T) {
	i := Issue{Severity: SeverityError, Path: "workflows[a]", Message: "bad"}
	s := i.String()
	for _, want := range []string{"error", "workflows[a]", "bad"} {
		if !strings.Contains(s, want) {
			t.Errorf("Issue.String() missing %q in %q", want, s)
		}
	}
	hostilePaths := []struct {
		name, path, want string
	}{
		{"line feed", "workflows[a\nDELETE http://evil.example/all]", `[error] workflows[a\nDELETE http://evil.example/all]: bad`},
		{"escape", "workflows[a\x1b[31m]", `[error] workflows[a\x1b[31m]: bad`},
		{"C1 next line", "workflows[a\u0085b]", `[error] workflows[a\u0085b]: bad`},
	}
	for _, c := range hostilePaths {
		t.Run(c.name, func(t *testing.T) {
			got := Issue{Severity: SeverityError, Path: c.path, Message: "bad"}.String()
			if got != c.want {
				t.Errorf("Issue.String() = %q, want %q", got, c.want)
			}
		})
	}
}

func mustParse(t *testing.T, src string) *model.ArazzoDocument {
	t.Helper()
	doc, err := parser.ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return doc
}

func containsMessage(issues []Issue, substr string) bool {
	for _, i := range issues {
		if strings.Contains(i.Message, substr) {
			return true
		}
	}
	return false
}

func TestSemanticValidatesStepWorkflowID(t *testing.T) {
	src := `
arazzo: "1.1.0"
sourceDescriptions:
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    steps:
      - stepId: local-ok
        workflowId: nested
      - stepId: local-missing
        workflowId: ghost-flow
      - stepId: qualified-ok
        workflowId: $sourceDescriptions.other.cleanup
      - stepId: qualified-missing
        workflowId: $sourceDescriptions.ghost.cleanup
      - stepId: malformed
        workflowId: $sourceDescriptions.other
  - workflowId: nested
    steps:
      - stepId: noop
        operationId: ping
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `target workflow "ghost-flow" does not exist`) {
		t.Errorf("expected dangling step workflowId issue, got %v", issues)
	}
	if !containsMessage(issues, `source description "ghost" does not exist`) {
		t.Errorf("expected unknown source-description issue, got %v", issues)
	}
	if !containsMessage(issues, `malformed workflowId reference "$sourceDescriptions.other"`) {
		t.Errorf("expected malformed reference issue, got %v", issues)
	}
	for _, i := range issues {
		if strings.Contains(i.Path, "steps[local-ok]") || strings.Contains(i.Path, "steps[qualified-ok]") {
			t.Errorf("valid step workflowId flagged: %s", i)
		}
	}
}

func TestSemanticValidatesComponentReferences(t *testing.T) {
	src := `
arazzo: "1.1.0"
components:
  parameters:
    page-size: { name: pageSize, in: query, value: 20 }
  successActions:
    finish: { name: finish, type: end }
  failureActions:
    give-up: { name: give-up, type: end }
workflows:
  - workflowId: wf
    steps:
      - stepId: list
        operationId: listThings
        parameters:
          - reference: $components.parameters.page-size
          - reference: $components.parameters.ghost
          - reference: $inputs.pageSize
        onSuccess:
          - reference: $components.successActions.finish
          - reference: $components.failureActions.give-up
        onFailure:
          - reference: $components.failureActions.give-up
          - reference: $components.failureActions.missing
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `component "ghost" does not exist in components.parameters`) {
		t.Errorf("expected dangling parameter component issue, got %v", issues)
	}
	if !containsMessage(issues, `malformed component reference "$inputs.pageSize"`) {
		t.Errorf("expected malformed reference issue, got %v", issues)
	}
	// A successActions slot referencing a failureActions component is a
	// kind mismatch, reported as malformed for that slot.
	if !containsMessage(issues, `malformed component reference "$components.failureActions.give-up": expected $components.successActions.<name>`) {
		t.Errorf("expected kind-mismatch issue, got %v", issues)
	}
	if !containsMessage(issues, `component "missing" does not exist in components.failureActions`) {
		t.Errorf("expected dangling failure action issue, got %v", issues)
	}
	for _, i := range issues {
		if strings.Contains(i.Message, "page-size") || strings.Contains(i.Message, `"finish"`) {
			t.Errorf("valid component reference flagged: %s", i)
		}
	}
}

func TestSemanticValidatesDependsOn(t *testing.T) {
	src := `
arazzo: "1.1.0"
sourceDescriptions:
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    dependsOn:
      - warmup
      - ghost-flow
      - $sourceDescriptions.other.prepare
      - $sourceDescriptions.ghost.prepare
    steps:
      - stepId: a
        operationId: op
  - workflowId: warmup
    steps:
      - stepId: noop
        operationId: op
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `target workflow "ghost-flow" does not exist`) {
		t.Errorf("expected dangling dependsOn issue, got %v", issues)
	}
	if !containsMessage(issues, `source description "ghost" does not exist`) {
		t.Errorf("expected unknown source in dependsOn, got %v", issues)
	}
	for _, i := range issues {
		if strings.Contains(i.Message, `"warmup"`) || strings.Contains(i.Message, `"other"`) {
			t.Errorf("valid dependsOn entry flagged: %s", i)
		}
	}
}

func TestSemanticValidatesWorkflowLevelDefaultsOnce(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    parameters:
      - reference: $components.parameters.ghost
    successActions:
      - name: jump
        type: goto
        stepId: nowhere
    failureActions:
      - name: bail
        type: end
        criteria:
          - condition: $steps.b.outputs.token == "x"
    steps:
      - stepId: a
        operationId: op
      - stepId: b
        operationId: op2
        outputs:
          token: $response.body#/token
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	dangling, target := 0, 0
	for _, i := range issues {
		if strings.Contains(i.Message, `component "ghost" does not exist`) {
			dangling++
			if !strings.Contains(i.Path, "workflows[wf].parameters[0]") {
				t.Errorf("workflow-level ref reported at wrong path: %s", i)
			}
		}
		if strings.Contains(i.Message, `target step "nowhere" does not exist`) {
			target++
			if !strings.Contains(i.Path, "workflows[wf].successActions[jump]") {
				t.Errorf("workflow-level action reported at wrong path: %s", i)
			}
		}
		// A workflow-level criteria may reference any declared step
		// (no existence ERROR), but the ordering hazard is warned.
		if i.Severity == SeverityError && strings.Contains(i.Message, "$steps.b.outputs.token") {
			t.Errorf("workflow-level criteria ref wrongly errored: %s", i)
		}
	}
	// Exactly once each, not once per inheriting step.
	if dangling != 1 || target != 1 {
		t.Errorf("workflow-level issues must be reported once (got dangling=%d target=%d): %v", dangling, target, issues)
	}
	if !containsMessage(issues, "does not exist yet for steps running before") {
		t.Errorf("expected the workflow-level ordering warning, got %v", issues)
	}
}

func TestSemanticRejectsSelfDependency(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    dependsOn: [wf]
    steps:
      - stepId: a
        operationId: op
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `workflow "wf" cannot depend on itself`) {
		t.Errorf("expected self-dependency issue, got %v", issues)
	}
}

func TestSemanticChecksCriterionContextRefs(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        successCriteria:
          - context: $steps.ghost.outputs.body
            condition: $.id == 1
            type: jsonpath
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `step "ghost" does not exist`) {
		t.Errorf("expected context reference issue, got %v", issues)
	}
}

func TestSemanticValidatesDottedOutputNames(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        outputs:
          user.id: $response.body#/id
      - stepId: b
        operationId: op2
        parameters:
          - name: known
            in: query
            value: $steps.a.outputs.user.id
          - name: ghost
            in: query
            value: $steps.a.outputs.no.such
          - name: pointer
            in: query
            value: $steps.a.outputs.user.id#/x
`
	doc := mustParse(t, src)
	issues := lintSemantic(doc)
	if !containsMessage(issues, `does not declare output "no.such"`) {
		t.Errorf("expected dotted-output existence issue, got %v", issues)
	}
	for _, i := range issues {
		if strings.Contains(i.Message, `"user.id"`) {
			t.Errorf("declared dotted output wrongly flagged: %s", i)
		}
	}
}

// TestSemanticReviewFindings covers hostile inputs the semantic pass
// used to accept: each document must yield an issue with the wanted
// path and message, and none containing unwanted.
func TestSemanticReviewFindings(t *testing.T) {
	tests := []struct {
		name, src, wantPath, want, unwanted string
	}{
		{
			name: "duplicate source description name",
			src: `
arazzo: "1.1.0"
sourceDescriptions:
  - { name: api, url: ./a.yaml }
  - { name: api, url: ./b.yaml }
workflows:
  - workflowId: wf
    steps: [{ stepId: a }]
`,
			wantPath: "sourceDescriptions[api]", want: `duplicate source description name "api"`,
		},
		{
			name: "workflow dependsOn cycle",
			src: `
arazzo: "1.1.0"
workflows:
  - { workflowId: a, dependsOn: [b], steps: [{ stepId: s }] }
  - { workflowId: b, dependsOn: [c], steps: [{ stepId: s }] }
  - { workflowId: c, dependsOn: [a], steps: [{ stepId: s }] }
`,
			wantPath: "workflows[a].dependsOn", want: "dependsOn cycle: a -> b -> c -> a",
		},
		{
			name: "step dependsOn cycle across workflows",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: w1
    steps:
      - { stepId: a, dependsOn: [b] }
      - { stepId: b, dependsOn: [$workflows.w2.steps.c] }
  - workflowId: w2
    steps:
      - { stepId: c, dependsOn: [$workflows.w1.steps.a] }
`,
			wantPath: "workflows[w1].steps[a].dependsOn", want: "dependsOn cycle: $workflows.w1.steps.a -> $workflows.w1.steps.b -> $workflows.w2.steps.c -> $workflows.w1.steps.a",
		},
		{
			name: "workflowId on a non-arazzo source",
			src: `
arazzo: "1.1.0"
sourceDescriptions:
  - { name: api, url: ./a.yaml, type: openapi }
workflows:
  - workflowId: wf
    dependsOn: [$sourceDescriptions.api.other]
    steps: [{ stepId: a, workflowId: $sourceDescriptions.api.other }]
`,
			wantPath: "workflows[wf].dependsOn", want: `source description "api" is of type "openapi"`,
		},
		{
			name: "retry with both stepId and workflowId",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        onFailure:
          - { name: r, type: retry, stepId: a, workflowId: wf }
`,
			wantPath: "workflows[wf].steps[a].onFailure[r]", want: "stepId and workflowId are mutually exclusive",
		},
		{
			name: "composite parameter value",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        parameters:
          - { name: f, in: query, value: { nested: [$steps.ghost.outputs.x] } }
`,
			wantPath: "workflows[wf].steps[a].parameters.f.nested[0]", want: `step "ghost" does not exist`,
		},
		{
			name: "selector object parameter value",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        parameters:
          - { name: f, in: query, value: { context: $steps.ghost.outputs.x, selector: $.id, type: jsonpath } }
`,
			wantPath: "workflows[wf].steps[a].parameters.f.context", want: `step "ghost" does not exist`,
		},
		{
			name: "replacement value",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        requestBody:
          payload: { id: 0 }
          replacements:
            - { target: /id, value: $steps.ghost.outputs.id }
`,
			wantPath: "workflows[wf].steps[a].requestBody.replacements[0].value", want: `step "ghost" does not exist`,
		},
		{
			name: "selector object output context",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        outputs:
          id: { context: $steps.b.outputs.body, selector: $.id, type: jsonpath }
      - stepId: b
        outputs: { body: $response.body }
`,
			wantPath: "workflows[wf].steps[a].outputs.id.context", want: `step "b" is not declared before this one`,
		},
		{
			name: "action parameters",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        onSuccess:
          - name: next
            type: goto
            workflowId: other
            parameters: [{ name: id, value: $steps.ghost.outputs.id }]
  - workflowId: other
    steps: [{ stepId: b }]
`,
			wantPath: "workflows[wf].steps[a].onSuccess[next].parameters.id", want: `step "ghost" does not exist`,
		},
		{
			name: "workflow-level criterion context warned",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    failureActions:
      - name: bail
        type: end
        criteria: [{ context: $steps.b.outputs.body, condition: $.ok, type: jsonpath }]
    steps:
      - stepId: a
      - stepId: b
        outputs: { body: $response.body }
`,
			wantPath: "workflows[wf].failureActions[bail].criteria.context", want: "does not exist yet for steps running before",
		},
		{
			name: "dotted stepId",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a.b
        outputs: { x: $response.body }
      - stepId: c
        parameters: [{ name: p, in: query, value: $steps.a.b.outputs.y }]
`,
			wantPath: "workflows[wf].steps[c].parameters.p", want: `step "a.b" does not declare output "y"`,
		},
		{
			name: "output name ending with a dot",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        outputs: { "foo.": $response.body }
      - stepId: b
        parameters: [{ name: p, in: query, value: $steps.a.outputs.foo. }]
        successCriteria: [{ condition: "$steps.a.outputs.bar. == 1" }]
`,
			wantPath: "workflows[wf].steps[b].successCriteria", want: `does not declare output "bar"`, unwanted: `"foo`,
		},
		{
			name: "unresolved step parameter index ignores inherited ones",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    parameters: [{ name: k, in: header, value: v }]
    steps:
      - stepId: a
        parameters: [{ reference: $components.parameters.ghost }]
`,
			wantPath: "workflows[wf].steps[a].parameters[0]", want: `component "ghost" does not exist`,
		},
		{
			name: "unresolved step action index ignores inherited ones",
			src: `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    failureActions: [{ name: bail, type: end }]
    steps:
      - stepId: a
        onFailure: [{ reference: $components.failureActions.ghost }]
`,
			wantPath: "workflows[wf].steps[a].onFailure[0]", want: `component "ghost" does not exist`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := lintSemantic(mustParse(t, tt.src))
			found := false
			for _, i := range issues {
				if i.Path == tt.wantPath && strings.Contains(i.Message, tt.want) {
					found = true
				}
				if tt.unwanted != "" && strings.Contains(i.Message, tt.unwanted) {
					t.Errorf("unexpected issue: %s", i)
				}
			}
			if !found {
				t.Errorf("want %s: %q, got %v", tt.wantPath, tt.want, issues)
			}
		})
	}
}

func TestSemanticLaterStepRefWithGoto(t *testing.T) {
	// a jumps to c, c jumps back to b: b runs after c, so b may read c's
	// output; d never runs before b, so b reading d stays an error.
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        onSuccess:
          - { name: skip, type: goto, stepId: c }
      - stepId: b
        parameters:
          - { name: token, in: query, value: $steps.c.outputs.token }
          - { name: late, in: query, value: $steps.d.outputs.late }
        onSuccess:
          - { name: done, type: end }
      - stepId: c
        outputs:
          token: $response.body#/token
        onSuccess:
          - { name: back, type: goto, stepId: b }
      - stepId: d
        outputs:
          late: $response.body#/late
`
	issues := lintSemantic(mustParse(t, src))
	var gotWarning, gotError bool
	for _, i := range issues {
		switch {
		case i.Severity == SeverityWarning && strings.Contains(i.Message, `step "c" is declared after this one`):
			gotWarning = true
		case i.Severity == SeverityError && strings.Contains(i.Message, `step "d" is not declared before this one`):
			gotError = true
		case i.Severity == SeverityError:
			t.Errorf("unexpected error: %s", i)
		}
	}
	if !gotWarning || !gotError {
		t.Errorf("want a goto warning for c and an error for d, got %v", issues)
	}
}

func TestSemanticDuplicateIDsInSortedOrder(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - { workflowId: z, steps: [{ stepId: y }, { stepId: y }, { stepId: x }, { stepId: x }] }
  - { workflowId: z, steps: [] }
  - { workflowId: a, steps: [] }
  - { workflowId: a, steps: [] }
`
	doc := mustParse(t, src)
	want := []string{`duplicate workflowId "a" (2 occurrences)`, `duplicate workflowId "z" (2 occurrences)`, `duplicate stepId "x" (2 occurrences)`, `duplicate stepId "y" (2 occurrences)`}
	for range 20 {
		var got []string
		for _, i := range lintSemantic(doc) {
			if strings.HasPrefix(i.Message, "duplicate") {
				got = append(got, i.Message)
			}
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("duplicates = %v, want %v", got, want)
		}
	}
}
