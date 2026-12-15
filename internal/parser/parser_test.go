package parser

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func mustParse(t *testing.T, src string) *model.ArazzoDocument {
	t.Helper()
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	return doc
}

const minimalYAML = `
arazzo: "1.1.0"
info:
  title: Minimal
  version: "1.0.0"
workflows:
  - workflowId: only-step
    steps:
      - stepId: ping
        operationId: ping
`

func examplesDir(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..", "examples")
}

func TestParseMinimalYAML(t *testing.T) {
	doc, err := ParseBytes([]byte(minimalYAML))
	if err != nil {
		t.Fatalf("ParseBytes returned error: %v", err)
	}
	if doc.Arazzo != "1.1.0" {
		t.Errorf("Arazzo = %q, want %q", doc.Arazzo, "1.1.0")
	}
	if doc.Title != "Minimal" {
		t.Errorf("Title = %q, want %q", doc.Title, "Minimal")
	}
	if len(doc.Workflows) != 1 {
		t.Fatalf("len(Workflows) = %d, want 1", len(doc.Workflows))
	}
	wf := doc.Workflows[0]
	if wf.WorkflowID != "only-step" {
		t.Errorf("WorkflowID = %q, want %q", wf.WorkflowID, "only-step")
	}
	if len(wf.Inputs) != 0 {
		t.Errorf("len(Inputs) = %d, want 0", len(wf.Inputs))
	}
	if len(wf.Steps) != 1 {
		t.Fatalf("len(Steps) = %d, want 1", len(wf.Steps))
	}
	if wf.Steps[0].StepID != "ping" {
		t.Errorf("StepID = %q, want %q", wf.Steps[0].StepID, "ping")
	}
	if wf.Steps[0].OperationID != "ping" {
		t.Errorf("OperationID = %q, want %q", wf.Steps[0].OperationID, "ping")
	}
}

func TestParseExampleShopYAML(t *testing.T) {
	doc, err := ParseFile(filepath.Join(examplesDir(t), "shop.arazzo.yaml"))
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if doc.Title != "Shop workflows" {
		t.Errorf("Title = %q, want %q", doc.Title, "Shop workflows")
	}

	wantWorkflows := []string{"happy-path-checkout", "payment-refused-path"}
	gotWorkflows := make([]string, 0, len(doc.Workflows))
	for _, w := range doc.Workflows {
		gotWorkflows = append(gotWorkflows, w.WorkflowID)
	}
	if !equalStringSlice(gotWorkflows, wantWorkflows) {
		t.Errorf("workflow IDs = %v, want %v", gotWorkflows, wantWorkflows)
	}

	happy := doc.Workflows[0]
	wantInputs := map[string]bool{"productId": true, "orderId": true, "acceptLanguage": true}
	for _, in := range happy.Inputs {
		if !wantInputs[in.Name] {
			t.Errorf("unexpected input %q", in.Name)
		}
		delete(wantInputs, in.Name)
	}
	if len(wantInputs) != 0 {
		t.Errorf("missing inputs: %v", wantInputs)
	}

	wantStepIDs := []string{"list-catalog", "get-product", "add-to-cart", "pay"}
	gotStepIDs := make([]string, 0, len(happy.Steps))
	for _, s := range happy.Steps {
		gotStepIDs = append(gotStepIDs, s.StepID)
	}
	if !equalStringSlice(gotStepIDs, wantStepIDs) {
		t.Errorf("step IDs = %v, want %v", gotStepIDs, wantStepIDs)
	}

	listCatalog := happy.Steps[0]
	if listCatalog.OperationID != "listProducts" {
		t.Errorf("OperationID = %q, want %q", listCatalog.OperationID, "listProducts")
	}
	if len(listCatalog.Parameters) != 3 {
		t.Errorf("len(Parameters) = %d, want 3", len(listCatalog.Parameters))
	}
	if len(listCatalog.Outputs) != 1 || listCatalog.Outputs[0].Name != "firstProductId" || listCatalog.Outputs[0].Expression != "$response.body#/items/0/id" {
		t.Errorf("Outputs = %+v, want firstProductId -> $response.body#/items/0/id", listCatalog.Outputs)
	}

	getProduct := happy.Steps[1]
	if getProduct.OperationID != "getProduct" {
		t.Errorf("OperationID = %q, want %q", getProduct.OperationID, "getProduct")
	}
	if len(getProduct.Parameters) != 2 || getProduct.Parameters[0].Name != "productId" || getProduct.Parameters[0].In != "path" {
		t.Errorf("Parameters = %+v, want productId in path + Accept-Language", getProduct.Parameters)
	}

	addToCart := happy.Steps[2]
	if addToCart.RequestBody == nil {
		t.Fatal("RequestBody is nil")
	}
	if addToCart.RequestBody.ContentType != "application/json" {
		t.Errorf("ContentType = %q, want %q", addToCart.RequestBody.ContentType, "application/json")
	}
	payload, ok := addToCart.RequestBody.Payload.(map[string]any)
	if !ok {
		t.Fatalf("Payload type = %T, want map[string]any", addToCart.RequestBody.Payload)
	}
	if payload["productId"] != "$inputs.productId" {
		t.Errorf("payload.productId = %v, want $inputs.productId", payload["productId"])
	}
	if len(addToCart.SuccessCriteria) != 2 {
		t.Errorf("len(SuccessCriteria) = %d, want 2", len(addToCart.SuccessCriteria))
	}

	wantWFOutputs := map[string]string{
		"totalSpent":    "$steps.add-to-cart.outputs.cartTotal",
		"transactionId": "$steps.pay.outputs.transactionId",
	}
	gotWFOutputs := make(map[string]string, len(happy.Outputs))
	for _, o := range happy.Outputs {
		gotWFOutputs[o.Name] = o.Expression
	}
	if !equalStringMap(gotWFOutputs, wantWFOutputs) {
		t.Errorf("workflow outputs = %v, want %v", gotWFOutputs, wantWFOutputs)
	}
}

func TestArazzoParseErrorMessage(t *testing.T) {
	err := &ArazzoParseError{Msg: "boom"}
	if got := err.Error(); got != "boom" {
		t.Errorf("Error() = %q, want %q", got, "boom")
	}
}

func TestParseErrorWrapsYAMLCause(t *testing.T) {
	_, err := ParseBytes([]byte("a: [unclosed"))
	var parseErr *ArazzoParseError
	if !errors.As(err, &parseErr) || parseErr.Unwrap() == nil {
		t.Fatalf("want an ArazzoParseError wrapping the YAML error, got %T: %v", err, err)
	}
	if !strings.HasPrefix(err.Error(), "invalid YAML: ") {
		t.Errorf("message = %q", err.Error())
	}
}

func TestParseFileMissing(t *testing.T) {
	if _, err := ParseFile("/no/such/path.yaml"); err == nil {
		t.Error("expected error for missing file")
	}
}

func TestParseStepOnFailureRetry(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        operationId: processPayment
        onFailure:
          - name: retry-transient
            type: retry
            stepId: pay
            retryAfter: 2000
            retryLimit: 2
            criteria:
              - condition: $statusCode >= 500
          - name: stop
            type: end
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	step := doc.Workflows[0].Steps[0]
	if len(step.OnFailure) != 2 {
		t.Fatalf("OnFailure length = %d, want 2", len(step.OnFailure))
	}
	retry := step.OnFailure[0]
	if retry.Type != "retry" || retry.StepID != "pay" || retry.RetryAfter != 2000 || retry.RetryLimit != 2 {
		t.Errorf("retry action = %+v", retry)
	}
	if len(retry.Criteria) != 1 || retry.Criteria[0].Condition != "$statusCode >= 500" {
		t.Errorf("retry criteria = %+v", retry.Criteria)
	}
	if step.OnFailure[1].Type != "end" {
		t.Errorf("second action = %+v, want type=end", step.OnFailure[1])
	}
}

func TestParseStepOnSuccessGoto(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: ping
        onSuccess:
          - name: jump-to-b
            type: goto
            stepId: b
            criteria:
              - condition: $response.body#/ok == true
      - stepId: b
        operationId: pong
`
	doc := mustParse(t, src)
	first := doc.Workflows[0].Steps[0]
	if len(first.OnSuccess) != 1 {
		t.Fatalf("OnSuccess length = %d, want 1", len(first.OnSuccess))
	}
	a := first.OnSuccess[0]
	if a.Type != "goto" || a.StepID != "b" {
		t.Errorf("goto action = %+v", a)
	}
}

func TestParseRetryAfterDecimalSeconds(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: pay
        onFailure:
          - name: retry-pay
            type: retry
            retryAfter: 1.5
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	a := doc.Workflows[0].Steps[0].OnFailure[0]
	if a.RetryAfter != 1.5 {
		t.Errorf("RetryAfter = %v, want 1.5 (spec: decimal seconds)", a.RetryAfter)
	}
	if a.RetryLimitSet {
		t.Errorf("RetryLimitSet should be false when retryLimit is absent")
	}
}

func TestParseRejectsNonMapping(t *testing.T) {
	_, err := ParseBytes([]byte("- just-a-list\n- of-strings\n"))
	var parseErr *ArazzoParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected ArazzoParseError, got %T: %v", err, err)
	}
}

func TestParseRejectsWorkflowWithoutID(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - summary: missing workflowId
    steps: []
`
	_, err := ParseBytes([]byte(src))
	var parseErr *ArazzoParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected ArazzoParseError, got %T: %v", err, err)
	}
}

func TestParseRejectsStepWithoutID(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: bad
    steps:
      - operationId: ping
`
	_, err := ParseBytes([]byte(src))
	var parseErr *ArazzoParseError
	if !errors.As(err, &parseErr) {
		t.Fatalf("expected ArazzoParseError, got %T: %v", err, err)
	}
}

func equalStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalStringMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestParseRequestBodyReplacements(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: create
        operationId: createThing
        requestBody:
          contentType: application/json
          payload:
            name: original
          replacements:
            - target: /name
              value: $inputs.token
            - value: orphan
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	body := doc.Workflows[0].Steps[0].RequestBody
	if body == nil {
		t.Fatal("RequestBody is nil")
		return // staticcheck SA5011 does not always see that t.Fatal stops the test
	}
	// The entry missing a target is dropped; only the valid one survives.
	if len(body.Replacements) != 1 {
		t.Fatalf("Replacements length = %d, want 1 (%+v)", len(body.Replacements), body.Replacements)
	}
	r := body.Replacements[0]
	if r.Target != "/name" || r.Value != "$inputs.token" {
		t.Errorf("replacement = %+v, want {/name $inputs.token}", r)
	}
}

func TestParseStepOperationPathAndWorkflowID(t *testing.T) {
	const src = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
workflows:
  - workflowId: wf
    steps:
      - stepId: by-path
        operationPath: '{$sourceDescriptions.petstore.url}#/paths/~1pet~1findByStatus/get'
      - stepId: by-workflow
        workflowId: other-flow
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	steps := doc.Workflows[0].Steps
	if len(steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2", len(steps))
	}
	if got, want := steps[0].OperationPath, "{$sourceDescriptions.petstore.url}#/paths/~1pet~1findByStatus/get"; got != want {
		t.Errorf("OperationPath = %q, want %q", got, want)
	}
	if steps[0].WorkflowID != "" || steps[0].OperationID != "" {
		t.Errorf("step by-path: unexpected WorkflowID %q / OperationID %q", steps[0].WorkflowID, steps[0].OperationID)
	}
	if got, want := steps[1].WorkflowID, "other-flow"; got != want {
		t.Errorf("WorkflowID = %q, want %q", got, want)
	}
	if steps[1].OperationPath != "" || steps[1].OperationID != "" {
		t.Errorf("step by-workflow: unexpected OperationPath %q / OperationID %q", steps[1].OperationPath, steps[1].OperationID)
	}
}

const componentsYAML = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
components:
  parameters:
    page-size:
      name: pageSize
      in: query
      value: 20
    broken: not-a-mapping
  successActions:
    finish:
      name: finish
      type: end
  failureActions:
    retry-later:
      name: retry-later
      type: retry
      retryAfter: 2.5
      retryLimit: 3
workflows:
  - workflowId: wf
    steps:
      - stepId: list
        operationId: listThings
        parameters:
          - reference: $components.parameters.page-size
          - reference: $components.parameters.page-size
            value: 50
          - reference: $components.parameters.ghost
        onSuccess:
          - reference: $components.successActions.finish
        onFailure:
          - reference: $components.failureActions.retry-later
`

func TestParseComponentsAndResolveReusableRefs(t *testing.T) {
	doc, err := ParseBytes([]byte(componentsYAML))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	// The non-mapping definition is skipped, only page-size survives.
	if len(doc.Components.Parameters) != 1 || len(doc.Components.SuccessActions) != 1 || len(doc.Components.FailureActions) != 1 {
		t.Fatalf("components not parsed: %+v", doc.Components)
	}
	step := doc.Workflows[0].Steps[0]
	if len(step.Parameters) != 3 {
		t.Fatalf("len(Parameters) = %d, want 3", len(step.Parameters))
	}
	// Plain reference: inlined as declared in components.
	p := step.Parameters[0]
	if p.Name != "pageSize" || p.In != "query" || p.Value != int64(20) {
		t.Errorf("inlined parameter = %+v, want pageSize/query/20", p)
	}
	if p.Reference != "" {
		t.Errorf("Reference must be cleared on resolution, got %q", p.Reference)
	}
	// Reusable value overrides the component's value.
	if v := step.Parameters[1].Value; v != int64(50) {
		t.Errorf("override value = %v, want 50", v)
	}
	if step.Parameters[1].Name != "pageSize" {
		t.Errorf("override kept component name: %+v", step.Parameters[1])
	}
	// Dangling reference: left unresolved for the linter to flag.
	if p := step.Parameters[2]; p.Name != "" || p.Reference != "$components.parameters.ghost" {
		t.Errorf("dangling ref should stay unresolved, got %+v", p)
	}
	// Actions inline the same way, clearing Reference.
	if a := step.OnSuccess[0]; a.Type != "end" || a.Name != "finish" || a.Reference != "" {
		t.Errorf("onSuccess not inlined: %+v", a)
	}
	fa := step.OnFailure[0]
	if fa.Type != "retry" || fa.RetryAfter != 2.5 || fa.RetryLimit != 3 || !fa.RetryLimitSet {
		t.Errorf("onFailure not inlined: %+v", fa)
	}
}

func TestComponentRefName(t *testing.T) {
	cases := []struct {
		ref, kind, name string
		ok              bool
	}{
		{"$components.parameters.page-size", "parameters", "page-size", true},
		{"$components.parameters.a.b", "parameters", "a.b", true},
		{"$components.successActions.finish", "successActions", "finish", true},
		{"$components.successActions.finish", "failureActions", "", false},
		{"$components.parameters.", "parameters", "", false},
		{"$inputs.pageSize", "parameters", "", false},
		{"", "parameters", "", false},
	}
	for _, tc := range cases {
		name, ok := ComponentRefName(tc.ref, tc.kind)
		if name != tc.name || ok != tc.ok {
			t.Errorf("ComponentRefName(%q, %q) = (%q, %v), want (%q, %v)", tc.ref, tc.kind, name, ok, tc.name, tc.ok)
		}
	}
}

const workflowDefaultsYAML = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
components:
  parameters:
    lang: { name: Accept-Language, in: header, value: en }
workflows:
  - workflowId: wf
    dependsOn:
      - warmup
      - $sourceDescriptions.other.prepare
    parameters:
      - name: apiKey
        in: header
        value: $inputs.apiKey
      - reference: $components.parameters.lang
    successActions:
      - name: finish
        type: end
    failureActions:
      - name: retry-later
        type: retry
        retryAfter: 2
        retryLimit: 3
    steps:
      - stepId: a
        operationId: opA
      - stepId: b
        operationId: opB
        parameters:
          - name: apiKey
            in: header
            value: override-key
        onFailure:
          - name: retry-later
            type: end
  - workflowId: warmup
    steps:
      - stepId: noop
        operationId: opC
`

func TestParseWorkflowDefaultsAndMerge(t *testing.T) {
	doc, err := ParseBytes([]byte(workflowDefaultsYAML))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	wf := doc.Workflows[0]
	if len(wf.DependsOn) != 2 || wf.DependsOn[0] != "warmup" {
		t.Errorf("DependsOn = %v", wf.DependsOn)
	}
	if len(wf.Parameters) != 2 || len(wf.SuccessActions) != 1 || len(wf.FailureActions) != 1 {
		t.Fatalf("workflow defaults not parsed: %+v", wf)
	}
	// The workflow-level reusable ref resolves like step-level ones.
	if p := wf.Parameters[1]; p.Name != "Accept-Language" || p.Reference != "" {
		t.Errorf("workflow-level reusable ref not resolved: %+v", p)
	}

	// Step a inherits everything.
	a := wf.Steps[0]
	if len(a.Parameters) != 2 || !a.Parameters[0].Inherited || a.Parameters[0].Name != "apiKey" {
		t.Errorf("step a parameters = %+v", a.Parameters)
	}
	if len(a.OnSuccess) != 1 || !a.OnSuccess[0].Inherited || a.OnSuccess[0].Type != "end" {
		t.Errorf("step a onSuccess = %+v", a.OnSuccess)
	}
	if len(a.OnFailure) != 1 || !a.OnFailure[0].Inherited || a.OnFailure[0].RetryLimit != 3 {
		t.Errorf("step a onFailure = %+v", a.OnFailure)
	}

	// Step b overrides apiKey (same name+in) and the retry-later action
	// (same name); the lang default is still inherited.
	b := wf.Steps[1]
	if len(b.Parameters) != 2 {
		t.Fatalf("step b parameters = %+v", b.Parameters)
	}
	if b.Parameters[0].Name != "Accept-Language" || !b.Parameters[0].Inherited {
		t.Errorf("step b should inherit only lang: %+v", b.Parameters)
	}
	if b.Parameters[1].Value != "override-key" || b.Parameters[1].Inherited {
		t.Errorf("step b own apiKey must win: %+v", b.Parameters[1])
	}
	if len(b.OnFailure) != 1 || b.OnFailure[0].Type != "end" || b.OnFailure[0].Inherited {
		t.Errorf("step b own retry-later must win: %+v", b.OnFailure)
	}

	// The second workflow declares no defaults: steps untouched.
	if len(doc.Workflows[1].Steps[0].Parameters) != 0 {
		t.Errorf("workflow without defaults must not gain parameters")
	}
}

func TestParseCriterionContextAndType(t *testing.T) {
	const src = `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        successCriteria:
          - condition: $statusCode == 200
          - context: $response.body
            condition: $.pets[0].id == 1
            type: jsonpath
          - context: $response.body
            condition: $[?count(@.pets) > 0]
            type:
              type: jsonpath
              version: draft-goessner-dispatch-jsonpath-00
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	crits := doc.Workflows[0].Steps[0].SuccessCriteria
	if len(crits) != 3 {
		t.Fatalf("len = %d, want 3", len(crits))
	}
	if crits[0].Type != "" || crits[0].Context != "" {
		t.Errorf("simple criterion must stay bare: %+v", crits[0])
	}
	if crits[1].Type != "jsonpath" || crits[1].Context != "$response.body" || crits[1].TypeVersion != "" {
		t.Errorf("scalar type form: %+v", crits[1])
	}
	if crits[2].Type != "jsonpath" || crits[2].TypeVersion != "draft-goessner-dispatch-jsonpath-00" {
		t.Errorf("Expression Type Object form: %+v", crits[2])
	}
}

func TestParseInputsRequiredAndNested(t *testing.T) {
	const src = `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    inputs:
      type: object
      required: [username]
      properties:
        username:
          type: string
        pageSize:
          type: integer
          default: 20
        address:
          type: object
          required: [city]
          properties:
            city: { type: string }
            zip: { type: string }
    steps:
      - stepId: a
        operationId: op
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	inputs := doc.Workflows[0].Inputs
	byName := map[string]struct {
		typ      string
		required bool
	}{}
	for _, in := range inputs {
		byName[in.Name] = struct {
			typ      string
			required bool
		}{in.Type, in.Required}
	}
	if len(inputs) != 5 {
		t.Fatalf("inputs = %+v, want username, pageSize, address, address.city, address.zip", inputs)
	}
	// The parent object row is kept so $inputs.address stays declared.
	if byName["address"].typ != "object" {
		t.Errorf("parent object row missing: %+v", byName)
	}
	if !byName["username"].required || byName["pageSize"].required {
		t.Errorf("required markers wrong: %+v", byName)
	}
	// Nested properties flatten to dotted names with their own required.
	if byName["address.city"].typ != "string" || !byName["address.city"].required {
		t.Errorf("nested required property wrong: %+v", byName)
	}
	if byName["address.zip"].required {
		t.Errorf("address.zip must not be required: %+v", byName)
	}
}

func TestParseCriterionFlatExpressionTypeForm(t *testing.T) {
	// The official schema validates the Criterion Expression Type Object
	// flat: `version` is a sibling of `type`.
	const src = `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        successCriteria:
          - context: $response.body
            condition: $.pets[0].id == 1
            type: jsonpath
            version: draft-goessner-dispatch-jsonpath-00
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	c := doc.Workflows[0].Steps[0].SuccessCriteria[0]
	if c.Type != "jsonpath" || c.TypeVersion != "draft-goessner-dispatch-jsonpath-00" {
		t.Errorf("flat form not parsed: %+v", c)
	}
}

func TestParseReplacementsKeepsExplicitEmptyTarget(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: op
        requestBody:
          payload: { a: 1 }
          replacements:
            - target: ""
              value: { b: 2 }
            - value: 3
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	repls := doc.Workflows[0].Steps[0].RequestBody.Replacements
	// target: "" is the valid RFC 6901 whole-document pointer and must be
	// kept; the entry with no target key at all stays dropped.
	if len(repls) != 1 {
		t.Fatalf("len(Replacements) = %d, want 1 (%v)", len(repls), repls)
	}
	if repls[0].Target != "" {
		t.Errorf("Target = %q, want empty", repls[0].Target)
	}
}

func TestParseSuccessCriteriaKeepsEmptyCondition(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
workflows:
  - workflowId: wf
    steps:
      - stepId: s1
        operationId: op
        successCriteria:
          - condition:
          - condition: $statusCode == 200
          - context: $response.body
            type: jsonpath
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	crits := doc.Workflows[0].Steps[0].SuccessCriteria
	// The empty condition stays visible (authoring mistake surfaced
	// downstream); the entry without a condition key stays dropped.
	if len(crits) != 2 {
		t.Fatalf("len(SuccessCriteria) = %d, want 2 (%v)", len(crits), crits)
	}
	if crits[0].Condition != "" {
		t.Errorf("Condition[0] = %q, want empty", crits[0].Condition)
	}
	if crits[1].Condition != "$statusCode == 200" {
		t.Errorf("Condition[1] = %q", crits[1].Condition)
	}
}

func TestParseAsyncStepFields(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
workflows:
  - workflowId: wf
    steps:
      - stepId: confirm
        channelPath: '{$sourceDescriptions.events.url}#/channels/orderConfirmed'
        action: receive
        correlationId: $inputs.correlationId
        timeout: 6000
        dependsOn: [place, $workflows.other.steps.x]
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}
	s := doc.Workflows[0].Steps[0]
	if s.ChannelPath != "{$sourceDescriptions.events.url}#/channels/orderConfirmed" || s.Action != "receive" ||
		s.CorrelationID != "$inputs.correlationId" || s.Timeout != 6000 ||
		len(s.DependsOn) != 2 || s.DependsOn[1] != "$workflows.other.steps.x" {
		t.Errorf("async fields not parsed: %+v", s)
	}
	if !s.IsAsync() {
		t.Error("a channelPath step should be async")
	}
}

func TestParseBytesRejectsHostileAliases(t *testing.T) {
	head := "arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nsourceDescriptions: [{name: s, url: ./s.yaml}]\nworkflows:\n  - workflowId: w\n    steps:\n      - stepId: a\n        operationId: op\n        requestBody:\n          payload: "
	bomb := "arazzo: 1.0.1\nx0: &x0 [a, a, a, a, a, a, a, a, a, a]\n"
	for i := 1; i < 8; i++ {
		bomb += fmt.Sprintf("x%d: &x%d [*x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	for name, src := range map[string]string{
		"cycle": head + "&a {self: *a}\n",
		"bomb":  bomb,
	} {
		if _, err := ParseBytes([]byte(src)); err == nil || !strings.Contains(err.Error(), "alias") {
			t.Errorf("%s: err = %v, want an alias error", name, err)
		}
	}
}

func TestParseFollowsAliasesAndMergeKeys(t *testing.T) {
	doc := mustParse(t, `
arazzo: "1.1.0"
x-ops: [&c-op opC]
x-defaults:
  step: &step
    operationId: op
    outputs: &outs
      id: $response.body#/id
  retry: &retry { name: again, type: retry, retryLimit: 2 }
workflows:
  - workflowId: wf
    steps:
      - <<: *step
        stepId: a
        onFailure: [*retry]
      - <<: [{stepId: ignored, operationId: other}, *step]
        stepId: b
        outputs: *outs
      - stepId: c
        operationId: *c-op
`)
	steps := doc.Workflows[0].Steps
	if len(steps) != 3 {
		t.Fatalf("steps = %+v", steps)
	}
	if a := steps[0]; a.StepID != "a" || a.OperationID != "op" || len(a.Outputs) != 1 || len(a.OnFailure) != 1 || a.OnFailure[0].RetryLimit != 2 {
		t.Errorf("merged step a = %+v", a)
	}
	// Explicit keys win, then earlier merged maps win over later ones.
	if b := steps[1]; b.StepID != "b" || b.OperationID != "other" || len(b.Outputs) != 1 || b.Outputs[0].Expression != "$response.body#/id" {
		t.Errorf("merged step b = %+v", b)
	}
	if c := steps[2]; c.OperationID != "opC" {
		t.Errorf("aliased scalar = %+v", c)
	}
}

func TestParseOutputSelectorObject(t *testing.T) {
	doc := mustParse(t, `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        outputs:
          plain: $response.body#/id
          picked:
            context: $steps.a.outputs.plain
            selector: $.items[0].id
            type: jsonpath
          versioned:
            context: $response.body
            selector: /id
            type: { type: jsonpointer, version: rfc6901 }
`)
	got := doc.Workflows[0].Steps[0].Outputs
	want := []model.OutputEntry{
		{Name: "plain", Expression: "$response.body#/id"},
		{Name: "picked", Context: "$steps.a.outputs.plain", Selector: "$.items[0].id", SelectorType: "jsonpath"},
		{Name: "versioned", Context: "$response.body", Selector: "/id", SelectorType: "jsonpointer", SelectorVersion: "rfc6901"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("outputs = %+v, want %+v", got, want)
	}
}

func TestParseActionParametersAndTargetSelectorType(t *testing.T) {
	doc := mustParse(t, `
arazzo: "1.1.0"
components:
  parameters:
    tok: { name: token, value: $steps.a.outputs.token }
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: op
        requestBody:
          payload: { id: 1 }
          replacements:
            - target: $.id
              targetSelectorType: jsonpath
              value: 2
            - target: /id
              targetSelectorType: { type: jsonpointer, version: rfc6901 }
              value: 3
        onSuccess:
          - name: next
            type: goto
            workflowId: other
            parameters:
              - name: id
                value: $steps.a.outputs.id
        onFailure:
          - name: cleanup
            type: goto
            workflowId: other
            parameters:
              - reference: $components.parameters.tok
`)
	s := doc.Workflows[0].Steps[0]
	if r := s.RequestBody.Replacements; len(r) != 2 || r[0].TargetSelectorType != "jsonpath" || r[1].TargetSelectorType != "jsonpointer" {
		t.Errorf("replacements = %+v", r)
	}
	if p := s.OnSuccess[0].Parameters; len(p) != 1 || p[0].Value != "$steps.a.outputs.id" {
		t.Errorf("onSuccess parameters = %+v", p)
	}
	if p := s.OnFailure[0].Parameters; len(p) != 1 || p[0].Name != "token" || p[0].Reference != "" {
		t.Errorf("onFailure reusable parameter not resolved: %+v", p)
	}
}

func TestParseStepActionsPrecedeWorkflowDefaults(t *testing.T) {
	doc := mustParse(t, `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    successActions:
      - { name: wf-end, type: end }
    failureActions:
      - { name: wf-retry, type: retry, retryLimit: 1 }
    steps:
      - stepId: a
        operationId: op
        onSuccess:
          - { name: own-end, type: end }
        onFailure:
          - { name: own-retry, type: retry, retryLimit: 5 }
`)
	s := doc.Workflows[0].Steps[0]
	if len(s.OnFailure) != 2 || s.OnFailure[0].Name != "own-retry" || !s.OnFailure[1].Inherited {
		t.Errorf("onFailure order = %+v", s.OnFailure)
	}
	if len(s.OnSuccess) != 2 || s.OnSuccess[0].Name != "own-end" || !s.OnSuccess[1].Inherited {
		t.Errorf("onSuccess order = %+v", s.OnSuccess)
	}
	if _, limit, ok := s.SelfRetry(); !ok || limit != 5 {
		t.Errorf("SelfRetry limit = %d, %v; want the step's own 5", limit, ok)
	}
}

func TestParseYAMLNumberFormsAndNullRetryLimit(t *testing.T) {
	src := `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    inputs:
      type: object
      required: [id]
      properties:
        id: { type: [string, "null"] }
        n: { type: integer, default: 0x10 }
    steps:
      - stepId: a
        operationId: op
        timeout: 1_000
        correlationId: { order: $inputs.id, n: 2 }
        onFailure:
          - { name: hex, type: retry, retryAfter: 0x2, retryLimit: 0o7 }
          - { name: nil, type: retry, retryLimit: null }
          - { name: bad, type: retry, retryLimit: many }
`
	doc, err := ParseBytes([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	wf := doc.Workflows[0]
	step := wf.Steps[0]
	if step.Timeout != 1000 {
		t.Errorf("Timeout = %d, want 1000", step.Timeout)
	}
	if hex := step.OnFailure[0]; hex.RetryAfter != 2 || hex.RetryLimit != 7 || !hex.RetryLimitSet {
		t.Errorf("hex/octal retry = %+v", hex)
	}
	if nilLimit := step.OnFailure[1]; nilLimit.RetryLimitSet {
		t.Errorf("retryLimit: null must keep the default, got %+v", nilLimit)
	}
	if bad := step.OnFailure[2]; bad.RetryLimitSet {
		t.Errorf("a non-integer retryLimit must keep the default, got %+v", bad)
	}
	if got := wf.Inputs[1].Default; got != int64(16) {
		t.Errorf("hex default = %#v, want int64(16)", got)
	}
	if got := wf.Inputs[0].TypeLabel(); got != "string | null, required" {
		t.Errorf("array type label = %q", got)
	}
	if step.CorrelationID != `{"n":2,"order":"$inputs.id"}` {
		t.Errorf("CorrelationID = %q", step.CorrelationID)
	}
}
