package hurlgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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
		{StepID: "a", OperationID: "getItem", Outputs: []model.OutputEntry{{Name: "loc", Expression: "$response.header.Location#/a"}}},
		{StepID: "b", OperationID: "getItem", Parameters: []model.Parameter{{Name: "X-Loc", In: "header", Value: "$steps.a.outputs.loc"}}},
	}})
	assertContains(t, out, "# unsupported capture (not translated): loc: $response.header.Location#/a\n")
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

func TestGenerateWarnsOnlyAboutBranchingItCannotFollow(t *testing.T) {
	cases := []struct {
		name        string
		step        model.Step
		warningName string // a header warning must name it; "" means no warning at all
	}{
		{"linear", model.Step{StepID: "a", OperationID: "getItem"}, ""},
		{"failure end and retry only", model.Step{StepID: "a", OperationID: "getItem", OnFailure: []model.FailureAction{{Type: "end"}, {Type: "retry"}}}, ""},
		{"success end", model.Step{StepID: "a", OperationID: "getItem", OnSuccess: []model.SuccessAction{{Type: "end"}}}, ""},
		{"failure goto", model.Step{StepID: "a", OperationID: "getItem", OnFailure: []model.FailureAction{{Type: "goto", StepID: "a"}}}, ""},
		{"success goto workflow", model.Step{StepID: "a", OperationID: "getItem", OnSuccess: []model.SuccessAction{{Type: "goto", WorkflowID: "other"}}}, "other"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}})
			if c.warningName == "" {
				assertNotContains(t, out, "# warning")
				return
			}
			assertWarningNames(t, out, c.warningName)
		})
	}
}

// commentLineBreaks are the line terminators the comment escaping
// handles; a lone "\r" counts, so no tool reads it as a new line.
var commentLineBreaks = []struct{ name, sep string }{
	{"LF", "\n"},
	{"CRLF", "\r\n"},
	{"CR", "\r"},
}

const injectedRequest = "DELETE http://evil/all"

// assertInjectionStaysCommented fails when the injected request became a
// Hurl line of its own, or when the readable part of the hostile value
// and the injected text are not both kept inside comment lines.
func assertInjectionStaysCommented(t *testing.T, out, readable string) {
	t.Helper()
	assertHurlParses(t, out)
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(out), "\n")
	readableKept, injectedKept := false, false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "DELETE") {
			t.Errorf("injected text escaped its comment: line %q\n--- output ---\n%s\n--- end ---", line, out)
		}
		if strings.HasPrefix(line, "#") {
			readableKept = readableKept || strings.Contains(line, readable)
			injectedKept = injectedKept || strings.Contains(line, "evil/all")
		}
	}
	if !readableKept || !injectedKept {
		t.Errorf("hostile value not kept in comments (readable %q: %v, injected text: %v)\n--- output ---\n%s\n--- end ---", readable, readableKept, injectedKept, out)
	}
}

func hostileServerSpec(serverURL string) string {
	return `
openapi: "3.1.0"
info: { title: Hostile, version: "1.0.0" }
servers:
  - url: ` + strconv.Quote(serverURL) + `
paths:
  /items:
    get:
      operationId: getItem
      responses: { "200": { description: ok } }
`
}

func TestGenerateKeepsHostileIdsInComments(t *testing.T) {
	for _, lb := range commentLineBreaks {
		hostile := "list-catalog" + lb.sep + injectedRequest
		t.Run("workflowId "+lb.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: hostile, Steps: []model.Step{{StepID: "a", OperationID: "getItem"}}},
				map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertInjectionStaysCommented(t, out, "list-catalog")
		})
		t.Run("stepId "+lb.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: hostile, OperationID: "getItem"}}},
				map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertInjectionStaysCommented(t, out, "list-catalog")
		})
	}
}

func TestGenerateKeepsHostileDocumentTextInComments(t *testing.T) {
	for _, lb := range commentLineBreaks {
		hostile := "list-catalog" + lb.sep + injectedRequest
		cases := []struct {
			name     string
			wf       model.Workflow
			sources  func(t *testing.T) map[string]*oasresolver.Source
			readable string // defaults to "list-catalog"
		}{
			{"workflowId step output names", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "delegate", WorkflowID: "other", Outputs: []model.OutputEntry{{Name: hostile, Expression: "$statusCode"}}},
				{StepID: "a", OperationID: "getItem"},
			}}, nil, ""},
			{"AsyncAPI step output names", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/c", Action: "receive",
					Outputs: []model.OutputEntry{{Name: hostile, Expression: "$message.payload#/id"}}},
				{StepID: "a", OperationID: "getItem"},
			}}, nil, ""},
			{"AsyncAPI step action", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "emit", ChannelPath: "{$sourceDescriptions.events.url}#/channels/c", Action: "send" + lb.sep + injectedRequest},
				{StepID: "a", OperationID: "getItem"},
			}}, nil, "send"},
			{"requestBody content-type", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				// The explicit header keeps the content type out of the
				// Content-Type request header, so only the comment carries it.
				{StepID: "a", OperationID: "getItem",
					Parameters:  []model.Parameter{{Name: "Content-Type", In: "header", Value: "text/plain"}},
					RequestBody: &model.RequestBody{ContentType: hostile, Payload: "x"}},
			}}, nil, ""},
			{"step description", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "getItem", Description: "first line\n" + hostile},
			}}, nil, ""},
			{"input names", model.Workflow{WorkflowID: "wf",
				Inputs: []model.InputProperty{{Name: hostile, Type: "string"}},
				Steps:  []model.Step{{StepID: "a", OperationID: "getItem"}},
			}, nil, ""},
			{"single-source servers default URL", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "getItem"},
			}}, func(t *testing.T) map[string]*oasresolver.Source {
				return map[string]*oasresolver.Source{"items": loadSource(t, hostileServerSpec("https://list-catalog.test"+lb.sep+injectedRequest))}
			}, ""},
			{"multi-source servers default URL", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "$sourceDescriptions.plain.getItem"},
				{StepID: "b", OperationID: "$sourceDescriptions.hostile.getItem"},
			}}, func(t *testing.T) map[string]*oasresolver.Source {
				return map[string]*oasresolver.Source{
					"plain":   loadSource(t, hostileServerSpec("https://plain.test")),
					"hostile": loadSource(t, hostileServerSpec("https://list-catalog.test"+lb.sep+injectedRequest)),
				}
			}, ""},
			{"multi-source source name", model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "$sourceDescriptions.plain.getItem"},
				{StepID: "b", OperationID: "$sourceDescriptions." + hostile + ".getItem"},
			}}, func(t *testing.T) map[string]*oasresolver.Source {
				return map[string]*oasresolver.Source{
					"plain": loadSource(t, hostileServerSpec("https://plain.test")),
					hostile: loadSource(t, hostileServerSpec("https://other.test")),
				}
			}, ""},
		}
		for _, c := range cases {
			t.Run(c.name+" "+lb.name, func(t *testing.T) {
				sources := map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)}
				if c.sources != nil {
					sources = c.sources(t)
				}
				out, err := Generate(c.wf, sources)
				if err != nil {
					t.Fatal(err)
				}
				readable := c.readable
				if readable == "" {
					readable = "list-catalog"
				}
				assertInjectionStaysCommented(t, out, readable)
			})
		}
	}
}

func TestGenerateKeepsPlainCommentLinesUnchanged(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "list-catalog-flow", Steps: []model.Step{
		{StepID: "delegate", WorkflowID: "other", Outputs: []model.OutputEntry{{Name: "orderId", Expression: "$statusCode"}, {Name: "total", Expression: "$statusCode"}}},
		{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/c", Action: "receive",
			Outputs: []model.OutputEntry{{Name: "eventId", Expression: "$message.payload#/id"}}},
		{StepID: "emit", ChannelPath: "{$sourceDescriptions.events.url}#/channels/c", Action: "send"},
		{StepID: "list-catalog", OperationID: "getItem", Description: "  List the catalog.\nThen move on.  ",
			Parameters:  []model.Parameter{{Name: "Content-Type", In: "header", Value: "text/plain"}},
			RequestBody: &model.RequestBody{ContentType: "text/plain; charset=utf-8", Payload: "x"}},
	}})
	for _, want := range []string{
		"# Workflow: list-catalog-flow\n",
		"# Step: list-catalog\n",
		"# Step: delegate\n",
		"# warning: outputs orderId, total are not captured; later references to them stay unresolved\n",
		"# warning: outputs eventId are not captured; later references to them stay unresolved\n",
		"# not supported: AsyncAPI receive step; no message sent or received, no request generated\n",
		"# not supported: AsyncAPI send step; no message sent or received, no request generated\n",
		"# Step: list-catalog\n# List the catalog.\n# Then move on.\n",
		"# requestBody content-type: text/plain; charset=utf-8\n",
	} {
		assertContains(t, out, want)
	}

	multi, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "$sourceDescriptions.flights.getItem"},
		{StepID: "b", OperationID: "$sourceDescriptions.hotels.getItem"},
	}}, map[string]*oasresolver.Source{
		"flights": loadSource(t, hostileServerSpec("https://flights.test/v1")),
		"hotels":  loadSource(t, hostileServerSpec("https://hotels.test")),
	})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, multi, "#   - baseUrl_flights (source flights), default (OpenAPI servers): https://flights.test/v1\n#   - baseUrl_hotels (source hotels), default (OpenAPI servers): https://hotels.test\n")

	single := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "a", OperationID: "getItem"}}})
	assertContains(t, single, "# Base URL (required): pass via `hurl --variable baseUrl=<endpoint>`\n")
	singleWithServer, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "a", OperationID: "getItem"}}},
		map[string]*oasresolver.Source{"items": loadSource(t, hostileServerSpec("https://items.test"))})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, singleWithServer, "#   default (OpenAPI servers): https://items.test\n")
}
