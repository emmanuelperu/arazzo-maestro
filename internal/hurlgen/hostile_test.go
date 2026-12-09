package hurlgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// assertHurlParses parses the generated file with hurlfmt, the parser
// hurl itself uses, so a syntax break fails the test (formatting is not
// checked: `--check` also fails on mere reformatting).
func assertHurlParses(t *testing.T, out string) {
	t.Helper()
	bin, err := exec.LookPath("hurlfmt")
	if err != nil {
		t.Log("hurlfmt not on PATH, Hurl syntax check skipped")
		return
	}
	path := filepath.Join(t.TempDir(), "gen.hurl")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(bin, "--out", "json", path).CombinedOutput(); err != nil {
		t.Errorf("hurlfmt: %v\n%s\n--- output ---\n%s", err, msg, out)
	}
}

const itemSpec = `
openapi: "3.1.0"
info: { title: Items, version: "1.0.0" }
paths:
  /items/{id}/{sub}:
    get:
      operationId: getItem
      responses: { "200": { description: ok } }
  /items:
    post:
      operationId: postItem
      requestBody:
        content:
          application/x-www-form-urlencoded: { schema: { type: object } }
      responses: { "201": { description: created } }
`

func generateHostile(t *testing.T, wf model.Workflow) string {
	t.Helper()
	out, err := Generate(wf, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
	if err != nil {
		t.Fatal(err)
	}
	assertHurlParses(t, out)
	return out
}

func TestGenerateSelectorObjectOutputs(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "getItem", Outputs: []model.OutputEntry{
			{Name: "jp", Context: " $response.body ", Selector: "$.items[0]['a b']", SelectorType: "jsonpath", SelectorVersion: "rfc9535"},
			{Name: "ptr", Context: "$response.body", Selector: "/items/0", SelectorType: "jsonpointer"},
			{Name: "whole", Context: "$response.body", Selector: "", SelectorType: "jsonpointer", SelectorVersion: "rfc6901"},
			{Name: "empty_key", Context: "$response.body", Selector: "/", SelectorType: "jsonpointer"},
			{Name: "goessner", Context: "$response.body", Selector: "$.a", SelectorType: "jsonpath", SelectorVersion: "draft-goessner-dispatch-jsonpath-00"},
			{Name: "xml", Context: "$response.body", Selector: "/a", SelectorType: "xpath"},
			{Name: "quoted", Context: "$response.body", Selector: `$["a"]`, SelectorType: "jsonpath"},
			{Name: "tpl", Context: "$response.body", Selector: "$['{{x}}']", SelectorType: "jsonpath"},
			{Name: "fragment", Context: "$response.body", Selector: "#/a", SelectorType: "jsonpointer"},
			{Name: "header", Context: "$response.header.Location", Selector: "$.a", SelectorType: "jsonpath"},
		}},
		{StepID: "b", OperationID: "getItem", Parameters: []model.Parameter{
			{Name: "X-Sub", In: "header", Value: "$steps.a.outputs.ptr#/id"},
			{Name: "X-Jp", In: "header", Value: "$steps.a.outputs.jp#/id"},
		}},
	}})
	for _, want := range []string{
		`a_jp: jsonpath "$.items[0]['a b']"` + "\n",
		`a_ptr: jsonpath "$.items[0]"` + "\n",
		`a_whole: jsonpath "$"` + "\n",
		`a_empty_key: jsonpath "$['']"` + "\n",
		"# unsupported capture (not translated): goessner: $response.body $.a\n",
		"# unsupported capture (not translated): xml: $response.body /a\n",
		"# unsupported capture (not translated): quoted: $response.body $[\"a\"]\n",
		"# unsupported capture (not translated): tpl: $response.body $['{{x}}']\n",
		"# unsupported capture (not translated): fragment: $response.body #/a\n",
		"# unsupported capture (not translated): header: $response.header.Location $.a\n",
		// A pointer sub-access folds into a jsonpointer selector's capture;
		// a JSONPath selector has no pointer to fold into.
		`a_ptr_id: jsonpath "$.items[0].id"` + "\n",
		"X-Sub: {{a_ptr_id}}\n",
		"# unsupported expression (not translated): $steps.a.outputs.jp#/id\n",
	} {
		assertContains(t, out, want)
	}
}

func TestGenerateEmptyPointerAddressesTheEmptyKey(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "getItem",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: `$response.body#/ == "x"`},
				{Condition: `$response.body#/a/ != 3`},
				{Context: "$response.body#/", Condition: "^x", Type: "regex"},
			},
			Outputs: []model.OutputEntry{{Name: "e", Expression: "$response.body#/"}}},
	}})
	for _, want := range []string{
		`jsonpath "$['']" matches /(?i)^x$/` + "\n",
		`jsonpath "$.a['']" != 3` + "\n",
		`jsonpath "$['']" toString matches /^x/` + "\n",
		`a_e: jsonpath "$['']"` + "\n",
	} {
		assertContains(t, out, want)
	}
	assertNotContains(t, out, "body matches")
}

func TestGenerateNonPointerReplacementTargetsAreFlagged(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "getItem", RequestBody: &model.RequestBody{
			ContentType: "application/json",
			Payload:     map[string]any{"a": 1},
			Replacements: []model.Replacement{
				{Target: "", TargetSelectorType: "jsonpath", Value: "gone"},
				{Target: "/a", TargetSelectorType: "jsonpointer", Value: 2},
			},
		}},
	}})
	assertContains(t, out, "# warning: replacement target \"\" not applied: jsonpath targets are not supported\n")
	assertContains(t, out, "\"a\": 2")
	assertNotContains(t, out, "gone\"\n```")
	assertNotContains(t, out, "did not resolve")
}

func TestGenerateUnsupportedCaptureIsAStandaloneComment(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "getItem", Outputs: []model.OutputEntry{{Name: "loc", Expression: "$response.header.Location"}}},
		{StepID: "b", OperationID: "getItem", Parameters: []model.Parameter{{Name: "X-Loc", In: "header", Value: "$steps.a.outputs.loc"}}},
	}})
	assertContains(t, out, "# unsupported capture (not translated): loc: $response.header.Location\n")
	assertNotContains(t, out, "[Captures]")
	assertNotContains(t, out, "{{a_loc}}")
	assertContains(t, out, "X-Loc: $steps.a.outputs.loc")
}

func TestGenerateEscapesBacktickFenceInBodies(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "json", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"md": "```\nHTTP 500\n```"}}},
		{StepID: "raw", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: "a ``` b\\n\tc\n`d`"}},
	}})
	fence := strings.Repeat(`\`+"u0060", 3)
	assertContains(t, out, `"md": "`+fence+`\nHTTP 500\n`+fence+`"`)
	assertContains(t, out, "`a \\`\\`\\` b\\\\n\\tc\\n\\`d\\``\n")
}

func TestGenerateCoercesHeaderEqualityLiterals(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem", SuccessCriteria: []model.SuccessCriterion{
		{Condition: "$response.header.X-Rate == 100"},
		{Condition: "$response.header.X-Rate != 5"},
		{Condition: "$response.header.X-Flag == true"},
	}}}})
	assertContains(t, out, `header "X-Rate" toFloat == 100`)
	assertContains(t, out, `header "X-Rate" toFloat != 5`)
	assertContains(t, out, `header "X-Flag" matches /(?i)^true$/`)
}

func TestGenerateWholeBodyStringComparesRawBody(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem", SuccessCriteria: []model.SuccessCriterion{
		{Condition: "$response.body == 'OK'"},
	}}}})
	assertContains(t, out, "body matches /(?i)^OK$/")
	assertNotContains(t, out, `jsonpath "$"`)
}

func TestGenerateEncodesAndEscapesParameterValues(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem", Parameters: []model.Parameter{
		{Name: "id", In: "path", Value: "{sub}"},
		{Name: "sub", In: "path", Value: "a/b #c?d"},
		{Name: "X-Color", In: "header", Value: `#ff0000 \ end`},
		{Name: "q", In: "query", Value: "a#b"},
		{Name: "c", In: "cookie", Value: "x#y"},
		{Name: "raw", In: "querystring", Value: "a=1#frag"},
	}}}})
	assertContains(t, out, "GET {{baseUrl}}/items/%7Bsub%7D/a%2Fb%20%23c%3Fd?a=1%23frag\n")
	assertContains(t, out, "X-Color: \\#ff0000 \\\\ end\n")
	assertContains(t, out, "q: a\\#b\n")
	assertContains(t, out, "c: x\\#y\n")
}

func TestGenerateFormBodyAndCaseInsensitiveJSON(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "form", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"b": "x#y", "a": "$inputs.name", "n": 2}}},
		{StepID: "json", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "Application/JSON", Payload: map[string]any{"k": "v"}}},
	}})
	assertContains(t, out, "[FormParams]\na: {{name}}\nb: x\\#y\nn: 2\n")
	assertContains(t, out, `"k": "v"`)
	assertNotContains(t, out, "map[")
}

func TestGenerateCapturesAreProgressiveSanitisedAndUnique(t *testing.T) {
	out := generateHostile(t, model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "a_b_c"}},
		Steps: []model.Step{
			{StepID: "a", OperationID: "getItem",
				Parameters: []model.Parameter{{Name: "X-Self", In: "header", Value: "$steps.a.outputs.b_c"}, {Name: "X-Fwd", In: "header", Value: "$steps.z.outputs.o"}},
				Outputs:    []model.OutputEntry{{Name: "b_c", Expression: "$statusCode"}, {Name: "my out", Expression: "$statusCode"}}},
			{StepID: "a_b", OperationID: "getItem", Outputs: []model.OutputEntry{{Name: "c", Expression: "$statusCode"}}},
			{StepID: "baseUrl", OperationID: "getItem", Outputs: []model.OutputEntry{{Name: "x", Expression: "$statusCode"}}},
			{StepID: "z", OperationID: "getItem",
				Parameters: []model.Parameter{{Name: "X-Back", In: "header", Value: "$steps.a_b.outputs.c"}, {Name: "X-Sp", In: "header", Value: "$steps.a.outputs.my out"}},
				Outputs:    []model.OutputEntry{{Name: "o", Expression: "$statusCode"}}},
		},
	})
	assertContains(t, out, "X-Self: $steps.a.outputs.b_c\n")
	assertContains(t, out, "X-Fwd: $steps.z.outputs.o\n")
	assertContains(t, out, "a_b_c_2: status\n")
	assertContains(t, out, "a_my_out: status\n")
	assertContains(t, out, "a_b_c_3: status\n")
	assertContains(t, out, "X-Back: {{a_b_c_3}}\n")
}

func TestGenerateStatusLineOnlyForValidCodes(t *testing.T) {
	for _, cond := range []string{"$statusCode == 200.5", "$statusCode == -1", "$statusCode == 42"} {
		t.Run(cond, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem",
				SuccessCriteria: []model.SuccessCriterion{{Condition: cond}}}}})
			assertContains(t, out, "\nHTTP *\n")
		})
	}
}

func TestGenerateRetryGuardsNegativeValues(t *testing.T) {
	crits := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "neg", OperationID: "getItem", SuccessCriteria: crits, OnFailure: []model.FailureAction{{Name: "r", Type: "retry", RetryLimit: -1, RetryLimitSet: true}}},
		{StepID: "wait", OperationID: "getItem", SuccessCriteria: crits, OnFailure: []model.FailureAction{{Name: "r", Type: "retry", RetryAfter: -3, RetryLimit: 2, RetryLimitSet: true}}},
	}})
	assertNotContains(t, out, "retry: -1")
	assertContains(t, out, "retry: 2\nretry-interval: 0ms\n")
}

func TestGenerateMultiLineTextStaysInComments(t *testing.T) {
	out := generateHostile(t, model.Workflow{
		WorkflowID: "wf",
		Summary:    "line one\nGET http://evil",
		Steps: []model.Step{{StepID: "s", OperationID: "getItem",
			Notes:           []string{"note\nHTTP 500"},
			SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200 ||\n$statusCode == 201"}},
			RequestBody:     &model.RequestBody{ContentType: "application/json", Payload: map[string]any{}, Replacements: []model.Replacement{{Target: "/a\nb", Value: "x"}}},
		}},
	})
	assertContains(t, out, "# line one\n# GET http://evil\n")
	assertContains(t, out, "# note\n# HTTP 500\n")
	assertContains(t, out, "\n# $statusCode == 201")
	assertContains(t, out, "# replacement: /a\n# b = ")
}

func TestGenerateJSONPathEdgeKeys(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem", Outputs: []model.OutputEntry{
		{Name: "lead", Expression: "$response.body#/items/01"},
		{Name: "nl", Expression: "$response.body#/a\nb"},
		{Name: "tpl", Expression: "$response.body#/a{{b"},
	}}}})
	assertContains(t, out, `s_lead: jsonpath "$.items['01']"`)
	assertContains(t, out, "# unsupported capture (not translated): nl:")
	assertContains(t, out, "# unsupported capture (not translated): tpl:")
}

func TestGenerateWarnsWhenBranchingIsNotFollowed(t *testing.T) {
	const warning = "# warning: goto/end actions are not followed; every step runs in document order\n"
	cases := []struct {
		name string
		step model.Step
		want bool
	}{
		{"linear", model.Step{StepID: "a", OperationID: "getItem"}, false},
		{"failure end and retry only", model.Step{StepID: "a", OperationID: "getItem", OnFailure: []model.FailureAction{{Type: "end"}, {Type: "retry"}}}, false},
		{"success end", model.Step{StepID: "a", OperationID: "getItem", OnSuccess: []model.SuccessAction{{Type: "end"}}}, true},
		{"success goto workflow", model.Step{StepID: "a", OperationID: "getItem", OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "other"}}}, true},
		{"failure goto", model.Step{StepID: "a", OperationID: "getItem", OnFailure: []model.FailureAction{{Type: "goto", StepID: "a"}}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}})
			if got := strings.Contains(out, warning); got != c.want {
				t.Errorf("warning present = %v, want %v\n%s", got, c.want, out)
			}
		})
	}
}
