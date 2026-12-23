package hurlgen

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode"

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

// hurlParsed is the part of `hurlfmt --out json` the injection tests
// read: the keys and options Hurl actually sees.
type hurlParsed struct {
	Entries []struct {
		Request struct {
			Method            string            `json:"method"`
			URL               string            `json:"url"`
			Headers           []hurlKeyValue    `json:"headers"`
			QueryStringParams []hurlKeyValue    `json:"query_string_params"`
			FormParams        []hurlKeyValue    `json:"form_params"`
			Cookies           []hurlKeyValue    `json:"cookies"`
			Options           []json.RawMessage `json:"options"`
		} `json:"request"`
		Response struct {
			Asserts []json.RawMessage `json:"asserts"`
		} `json:"response"`
	} `json:"entries"`
}

type hurlKeyValue struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// parseHurl parses the generated file with hurlfmt; ok=false when
// hurlfmt is missing or the file does not parse (the latter fails the
// test).
func parseHurl(t *testing.T, out string) (hurlParsed, bool) {
	t.Helper()
	var parsed hurlParsed
	bin, err := exec.LookPath("hurlfmt")
	if err != nil {
		t.Log("hurlfmt not on PATH, Hurl syntax check skipped")
		return parsed, false
	}
	path := filepath.Join(t.TempDir(), "gen.hurl")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(bin, "--out", "json", path).CombinedOutput()
	if err != nil {
		t.Errorf("hurlfmt: %v\n%s\n--- output ---\n%s", err, raw, out)
		return parsed, false
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("hurlfmt json: %v\n%s", err, raw)
	}
	return parsed, true
}

var requestLineRe = regexp.MustCompile(`^(GET|HEAD|POST|PUT|DELETE|CONNECT|OPTIONS|TRACE|PATCH) `)

// assertSingleRequest checks, on the text alone (hurlfmt may be missing), that
// the one-step output holds exactly one request line, no injected
// request or [Options] section, no live {{x}} template, and at most
// maxLines non-comment lines between the request line and the response.
func assertSingleRequest(t *testing.T, out string, maxLines int) {
	t.Helper()
	lines := strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(out), "\n")
	requests, inRequest, requestLines := 0, false, 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		switch {
		case requestLineRe.MatchString(trimmed):
			requests++
			inRequest = true
			continue
		case strings.HasPrefix(trimmed, "HTTP "):
			inRequest = false
		case inRequest:
			requestLines++
		}
		if strings.HasPrefix(trimmed, "[Options]") {
			t.Errorf("injected [Options] section: line %q", line)
		}
		if strings.Contains(line, "{{x}}") {
			t.Errorf("document text became a live Hurl template: line %q", line)
		}
	}
	if requests != 1 {
		t.Errorf("got %d request lines, want 1", requests)
	}
	if requestLines > maxLines {
		t.Errorf("got %d non-comment request lines, want at most %d", requestLines, maxLines)
	}
	if t.Failed() {
		t.Logf("--- output ---\n%s\n--- end ---", out)
	}
}

// hostileKeyNames are parameter names that break a Hurl key line when
// written verbatim; each contains "X-Ok" so a comment naming a dropped
// parameter can be found.
var hostileKeyNames = []struct{ name, key string }{
	{"LF request line", "X-Ok: 1\nDELETE http://evil.local/pwn\nX-Rest"},
	{"CR request line", "X-Ok\rDELETE http://evil.local/pwn\rX-Rest"},
	{"CRLF request line", "X-Ok: 1\r\nDELETE http://evil.local/pwn\r\nX-Rest"},
	{"LF Options section", "X-Ok: 1\n[Options]\nverbose: true\n#"},
	{"colon", "X-Ok:evil"},
	{"hash", "X-Ok#evil"},
	{"template", "X-Ok{{x}}"},
}

// assertKeyKeptOrDropped checks with hurlfmt that the request carries no
// key but the hostile one (or the allowed extras) and no option, and
// that the hostile key either reaches Hurl unchanged or is named in a
// comment because it was left out.
func assertKeyKeptOrDropped(t *testing.T, out, location, key string, extra ...string) {
	t.Helper()
	// Without hurlfmt, a key written verbatim (unescaped ':' or '#') is
	// the visible symptom.
	for _, line := range strings.Split(out, "\n") {
		if !strings.HasPrefix(line, "#") && strings.Contains(line, key) {
			t.Errorf("hostile %s key written verbatim: line %q", location, line)
		}
	}
	parsed, ok := parseHurl(t, out)
	if !ok {
		return
	}
	if len(parsed.Entries) != 1 {
		t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
	}
	req := parsed.Entries[0].Request
	if len(req.Options) != 0 {
		t.Errorf("injected options: %s", req.Options)
	}
	collections := map[string][]hurlKeyValue{
		"header": req.Headers, "query": req.QueryStringParams, "cookie": req.Cookies, "form": req.FormParams,
	}
	allowed := map[string]bool{key: true}
	for _, e := range extra {
		allowed[e] = true
	}
	kept := false
	for loc, kvs := range collections {
		for _, kv := range kvs {
			if !allowed[kv.Name] {
				t.Errorf("unexpected %s key %q read by Hurl", loc, kv.Name)
			}
			if loc == location && kv.Name == key {
				kept = true
			}
		}
	}
	if kept {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "#") && strings.Contains(line, "X-Ok") {
			return
		}
	}
	t.Errorf("%s key %q neither sent as is nor named in a comment\n--- output ---\n%s", location, key, out)
}

func TestGenerateEscapesOrDropsHostileParameterNames(t *testing.T) {
	locations := []struct {
		location string
		maxLines int
		extra    []string
		step     func(key string) model.Step
	}{
		{"header", 1, nil, func(key string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: key, In: "header", Value: "v"}}}
		}},
		{"query", 2, nil, func(key string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: key, In: "query", Value: "v"}}}
		}},
		{"cookie", 2, nil, func(key string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: key, In: "cookie", Value: "v"}}}
		}},
		{"form", 3, []string{"Content-Type"}, func(key string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{key: "v"}}}
		}},
	}
	for _, loc := range locations {
		for _, h := range hostileKeyNames {
			t.Run(loc.location+" "+h.name, func(t *testing.T) {
				out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{loc.step(h.key)}},
					map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
				if err != nil {
					t.Fatal(err)
				}
				assertSingleRequest(t, out, loc.maxLines)
				assertKeyKeptOrDropped(t, out, loc.location, h.key, loc.extra...)
			})
		}
	}
}

func apiKeySpec(in, name string) string {
	return `
openapi: "3.1.0"
info: { title: Keyed, version: "1.0.0" }
paths:
  /items:
    get:
      operationId: getItems
      security: [ { key: [] } ]
      responses: { "200": { description: ok } }
components:
  securitySchemes:
    key: { type: apiKey, in: ` + in + `, name: ` + strconv.Quote(name) + ` }
`
}

func TestGenerateEscapesOrDropsHostileAPIKeyNames(t *testing.T) {
	for _, loc := range []struct {
		in       string
		maxLines int
	}{{"header", 1}, {"query", 2}, {"cookie", 2}} {
		for _, h := range hostileKeyNames {
			t.Run(loc.in+" "+h.name, func(t *testing.T) {
				out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItems"}}},
					map[string]*oasresolver.Source{"keyed": loadSource(t, apiKeySpec(loc.in, h.key))})
				if err != nil {
					t.Fatal(err)
				}
				assertSingleRequest(t, out, loc.maxLines)
				assertKeyKeptOrDropped(t, out, loc.in, h.key)
			})
		}
	}
}

func TestGenerateKeepsHostileContentTypeOnItsHeaderLine(t *testing.T) {
	for _, ct := range []struct{ name, value string }{
		{"LF request line", "application/json\nDELETE http://evil.local/pwn"},
		{"CRLF request line", "application/json\r\nDELETE http://evil.local/pwn"},
		{"CR request line", "application/json\rDELETE http://evil.local/pwn"},
		{"LF Options section", "text/plain\n[Options]\nverbose: true"},
		{"template", "text/{{x}}"},
	} {
		t.Run(ct.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{ContentType: ct.value, Payload: "x"}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			// Content-Type line plus a one-line or fenced body.
			assertSingleRequest(t, out, 4)
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
			req := parsed.Entries[0].Request
			if len(req.Options) != 0 {
				t.Errorf("injected options: %s", req.Options)
			}
			for _, h := range req.Headers {
				if h.Name != "Content-Type" {
					t.Errorf("unexpected header %q read by Hurl\n--- output ---\n%s", h.Name, out)
				}
			}
		})
	}
}

func TestGeneratePercentEncodesControlCharactersInQuerystring(t *testing.T) {
	for _, qs := range []struct{ name, value, encoded string }{
		{"LF", "a=1\nX-Injected: yes", "%0A"},
		{"CRLF", "a=1\r\nX-Injected: yes", "%0D%0A"},
		{"CR", "a=1\rX-Injected: yes", "%0D"},
		{"tab", "a=1\tb=2", "%09"},
	} {
		t.Run(qs.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "raw", In: "querystring", Value: qs.value}}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertSingleRequest(t, out, 0)
			var requestLine string
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "POST ") {
					requestLine = line
					break
				}
			}
			if strings.ContainsAny(requestLine, "\r\t") {
				t.Errorf("request line keeps a control character: %q", requestLine)
			}
			if !strings.HasPrefix(requestLine, "POST {{baseUrl}}/items?a=1") || !strings.Contains(strings.ToUpper(requestLine), qs.encoded) {
				t.Errorf("request line %q: want POST {{baseUrl}}/items?a=1... with %s", requestLine, qs.encoded)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
			if h := parsed.Entries[0].Request.Headers; len(h) != 0 {
				t.Errorf("injected headers %v\n--- output ---\n%s", h, out)
			}
		})
	}
}

func TestGenerateDegradesUnsafeJSONPathCriteriaToComments(t *testing.T) {
	for _, c := range []struct {
		name, query string
		checked     bool
	}{
		{"plain query is checked", "$.a", true},
		{"baseUrl template", "$[?@.a == '{{baseUrl}}']", false},
		{"unknown template", "$['{{x}}']", false},
		{"control character", "$.a\x01", false},
		{"control character in filter", "$[?@.a == 'x\x01y']", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", SuccessCriteria: []model.SuccessCriterion{
					{Context: "$response.body", Type: "jsonpath", Condition: c.query},
				}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			if c.checked {
				assertContains(t, out, `jsonpath "`+c.query+`" exists`+"\n")
			} else {
				assertContains(t, out, "# not checked: [jsonpath] ")
			}
			for _, line := range strings.Split(out, "\n") {
				if !strings.HasPrefix(line, "jsonpath ") {
					continue
				}
				if strings.Contains(line, "{{") || strings.Contains(line, `\x`) || strings.ContainsFunc(line, unicode.IsControl) {
					t.Errorf("unsafe JSONPath query emitted as an assert: %q", line)
				}
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1", len(parsed.Entries))
			}
			if got, want := len(parsed.Entries[0].Response.Asserts), map[bool]int{true: 1, false: 0}[c.checked]; got != want {
				t.Errorf("got %d asserts, want %d\n--- output ---\n%s", got, want, out)
			}
		})
	}
}

// requestLineOf returns the first line of out starting with method.
func requestLineOf(out, method string) string {
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, method+" ") {
			return line
		}
	}
	return ""
}

func TestGeneratePercentEncodesBackslashesInQuerystring(t *testing.T) {
	for _, qs := range []struct{ name, value string }{
		{"trailing backslash", `a=1\`},
		{"unicode escape text", `a=\u{a}b`},
	} {
		t.Run(qs.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "raw", In: "querystring", Value: qs.value}}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertSingleRequest(t, out, 0)
			line := requestLineOf(out, "POST")
			if strings.Contains(line, `\`) || !strings.Contains(strings.ToUpper(line), "%5C") {
				t.Errorf("request line %q: want the backslash percent-encoded as %%5C", line)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
			if u := parsed.Entries[0].Request.URL; strings.ContainsFunc(u, unicode.IsControl) {
				t.Errorf("Hurl reads a control character in the URL %q\n--- output ---\n%s", u, out)
			}
		})
	}
}

func TestGenerateKeepsNewlinesInsideBracesOffTheRequestLine(t *testing.T) {
	const hostile = "a={{x\nDELETE http://evil.local/pwn\n}}"
	for _, c := range []struct {
		name string
		step model.Step
	}{
		{"querystring", model.Step{StepID: "s", OperationID: "postItem",
			Parameters: []model.Parameter{{Name: "raw", In: "querystring", Value: hostile}}}},
		{"path", model.Step{StepID: "s", OperationID: "getItem",
			Parameters: []model.Parameter{{Name: "id", In: "path", Value: hostile}, {Name: "sub", In: "path", Value: "s"}}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}},
				map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertSingleRequest(t, out, 0)
			for _, line := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(out), "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), "DELETE") || strings.HasPrefix(strings.TrimSpace(line), "}}") {
					t.Errorf("hostile value split the request line: line %q", line)
				}
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Errorf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
		})
	}
}

func TestGenerateLeavesOutEmptyParameterNames(t *testing.T) {
	for _, c := range []struct {
		location string
		step     model.Step
	}{
		{"header", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "", In: "header", Value: "v"}}}},
		{"query", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "", In: "query", Value: "v"}}}},
		{"cookie", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "", In: "cookie", Value: "v"}}}},
		{"form", model.Step{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"": "v", "k": "w"}}}},
	} {
		t.Run(c.location, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}},
				map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(strings.TrimSpace(line), ":") {
					t.Errorf("key line with an empty name: %q\n--- output ---\n%s", line, out)
				}
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1", len(parsed.Entries))
			}
			req := parsed.Entries[0].Request
			for _, kvs := range [][]hurlKeyValue{req.Headers, req.QueryStringParams, req.Cookies, req.FormParams} {
				for _, kv := range kvs {
					if kv.Name == "" {
						t.Errorf("Hurl reads an empty key\n--- output ---\n%s", out)
					}
				}
			}
		})
	}
}

func TestGenerateWritesBracketedKeysReadably(t *testing.T) {
	for _, c := range []struct {
		location, section string
		in                string
	}{
		{"header", "", "header"},
		{"query", "[QueryStringParams]\n", "query"},
	} {
		t.Run(c.location, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "filter[status]", In: c.in, Value: "v"}}},
			}})
			// '[' and ']' are not tchar (RFC 9110 section 5.6.2): no valid header name.
			if c.location == "header" {
				named := false
				for _, line := range strings.Split(out, "\n") {
					if strings.HasPrefix(line, "#") {
						named = named || (strings.Contains(line, "not sent:") && strings.Contains(line, "filter[status]"))
					} else if strings.Contains(line, "filter") {
						t.Errorf("header filter[status] written to the request: line %q", line)
					}
				}
				if !named {
					t.Errorf("no `not sent:` comment names filter[status]\n--- output ---\n%s", out)
				}
				return
			}
			assertContains(t, out, "\n"+c.section+"filter[status]: v\n")
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			req := parsed.Entries[0].Request
			kvs := map[string][]hurlKeyValue{"header": req.Headers, "query": req.QueryStringParams}[c.location]
			if len(kvs) != 1 || kvs[0].Name != "filter[status]" {
				t.Errorf("Hurl reads %s keys %v, want [filter[status]]", c.location, kvs)
			}
		})
	}
}

func TestGenerateKeepsMultiLineRegexCriteriaOnOneLine(t *testing.T) {
	const pattern = "ok\nDELETE https://evil.example/wipe\nHTTP 200\n# "
	for _, c := range []struct{ name, context, condition string }{
		{"body LF", "$response.body", pattern},
		{"body CR", "$response.body", strings.ReplaceAll(pattern, "\n", "\r")},
		{"status LF", "$statusCode", "2\nDELETE https://evil.example/wipe\nHTTP 200\n# "},
		{"header LF", "$response.header.X-Trace", pattern},
		{"body pointer LF", "$response.body#/a", pattern},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", SuccessCriteria: []model.SuccessCriterion{
					{Context: c.context, Type: "regex", Condition: c.condition},
				}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			if err != nil {
				t.Fatal(err)
			}
			assertSingleRequest(t, out, 0)
			responses := 0
			for _, line := range strings.Split(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(out), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "HTTP") {
					responses++
				}
				if strings.HasPrefix(trimmed, "DELETE") {
					t.Errorf("regex pattern added a line: %q", line)
				}
			}
			if responses != 1 {
				t.Errorf("got %d HTTP response lines, want 1\n--- output ---\n%s", responses, out)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Errorf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
		})
	}
}

func TestGenerateEscapesControlCharactersInParameterValues(t *testing.T) {
	locations := []struct {
		location string
		step     func(value string) model.Step
	}{
		{"header", func(v string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "X-Val", In: "header", Value: v}}}
		}},
		{"query", func(v string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "q", In: "query", Value: v}}}
		}},
		{"cookie", func(v string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "c", In: "cookie", Value: v}}}
		}},
		{"form", func(v string) model.Step {
			return model.Step{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"f": v}}}
		}},
	}
	for _, loc := range locations {
		for _, ctl := range []struct{ name, char string }{{"NUL", "\x00"}, {"VT", "\x0b"}, {"ESC", "\x1b"}} {
			t.Run(loc.location+" "+ctl.name, func(t *testing.T) {
				value := "a" + ctl.char + "b"
				out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{loc.step(value)}},
					map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(out, ctl.char) {
					t.Errorf("raw %s control character written to the .hurl file\n--- output ---\n%q", ctl.name, out)
				}
				// A NUL is not allowed in an HTTP header value (RFC 9110
				// section 5.5): the header is left out with a comment.
				if loc.location == "header" && ctl.name == "NUL" {
					named := false
					for _, line := range strings.Split(out, "\n") {
						if strings.HasPrefix(line, "#") {
							named = named || (strings.Contains(line, "not sent:") && strings.Contains(line, "X-Val"))
						} else if strings.Contains(line, "X-Val") {
							t.Errorf("header with a NUL value written to the request: line %q", line)
						}
					}
					if !named {
						t.Errorf("no `not sent:` comment names X-Val\n--- output ---\n%q", out)
					}
					return
				}
				parsed, ok := parseHurl(t, out)
				if !ok {
					return
				}
				if len(parsed.Entries) != 1 {
					t.Fatalf("got %d Hurl entries, want 1", len(parsed.Entries))
				}
				req := parsed.Entries[0].Request
				kvs := map[string][]hurlKeyValue{"header": req.Headers, "query": req.QueryStringParams, "cookie": req.Cookies, "form": req.FormParams}[loc.location]
				found := false
				for _, kv := range kvs {
					if kv.Name != "Content-Type" {
						found = true
						if kv.Value != value {
							t.Errorf("Hurl reads %s value %q, want %q", loc.location, kv.Value, value)
						}
					}
				}
				if !found {
					t.Errorf("%s parameter missing from the request\n--- output ---\n%q", loc.location, out)
				}
			})
		}
	}
}

func TestGenerateOmitsFormSectionWithOnlyEmptyKeys(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"": "v"}}},
	}})
	assertNotContains(t, out, "[FormParams]")
}

// A structured payload under a non-JSON or unknown content type is sent
// as JSON, as k6gen does with JSON.stringify, never as Go's map syntax.
// Literal '{{' stay as is (a { escape would change non-JSON data)
// and keep the templating warning.
func TestGenerateStructuredBodyUnderNonJSONContentTypeIsJSON(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "xml", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "application/x-unknown", Payload: map[string]any{"k": "v", "n": []any{1, "$inputs.name"}}}},
		{StepID: "braces", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: map[string]any{"t": "{{x}}"}}},
		{StepID: "html", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: map[string]any{"h": "<b>&"}}},
	}})
	assertContains(t, out, `"h": "<b>&"`)
	assertNotContains(t, out, "map[")
	assertContains(t, out, "```\n{\n  \"k\": \"v\",\n  \"n\": [\n    1,\n    \"{{name}}\"\n  ]\n}\n```\n")
	assertContains(t, out, "# warning: literal '{{' in the body is interpreted by Hurl templating at run time\n```\n{\n  \"t\": \"{{x}}\"\n}\n```\n")
}

// pathKeySpec declares one operation whose OpenAPI path key is key, with
// a path parameter id and a query parameter q.
func pathKeySpec(key string) string {
	return `
openapi: "3.1.0"
info: { title: Keys, version: "1.0.0" }
paths:
  ` + strconv.Quote(key) + `:
    get:
      operationId: getOdd
      responses: { "200": { description: ok } }
`
}

// hostilePathKeys are OpenAPI path keys whose text, written verbatim,
// would split the request, start a comment, a query or a fragment.
var hostilePathKeys = []struct{ name, key string }{
	{"space", "/a b/{id}"},
	{"hash", "/a#c/{id}"},
	{"query and fragment", "/a b/{id}?admin=1#frag"},
	{"newline request", "/a b#c\nGET https://evil.test/{id}"},
}

func TestGeneratePercentEncodesOpenAPIPathKeys(t *testing.T) {
	for _, c := range hostilePathKeys {
		t.Run(c.name, func(t *testing.T) {
			out, err := Generate(model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getOdd", Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "1"},
				{Name: "q", In: "query", Value: "v"},
			}}}}, map[string]*oasresolver.Source{"keys": loadSource(t, pathKeySpec(c.key))})
			if err != nil {
				t.Fatal(err)
			}
			assertSingleRequest(t, out, 2)
			line := requestLineOf(out, "GET")
			path, ok := strings.CutPrefix(line, "GET {{baseUrl}}")
			if !ok {
				t.Fatalf("request line %q does not start with GET {{baseUrl}}\n--- output ---\n%s", line, out)
			}
			if strings.ContainsAny(path, " \t?#") || strings.ContainsFunc(path, unicode.IsControl) {
				t.Errorf("request path %q keeps a space, '?', '#' or a control character: want it percent-encoded", path)
			}
			want := strings.ReplaceAll(c.key, "{id}", "1")
			if decoded, err := neturl.PathUnescape(path); err != nil || decoded != want {
				t.Errorf("request path %q decodes to %q (%v), want %q", path, decoded, err, want)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
			req := parsed.Entries[0].Request
			if q := req.QueryStringParams; len(q) != 1 || q[0].Name != "q" || q[0].Value != "v" {
				t.Errorf("Hurl reads query params %v, want [q=v]", q)
			}
			if strings.ContainsAny(req.URL, "?#") {
				t.Errorf("Hurl reads URL %q with a query or fragment from the path key", req.URL)
			}
		})
	}
}

// headerBreaks are values that make a header name a non-token or a
// header value carry CR, LF or NUL; absent is a text no non-comment line
// may hold once the header is left out.
func hostileHeaderSteps() []struct {
	name, absent, named string
	wf                  model.Workflow
	spec                string
} {
	param := func(name, value string) model.Workflow {
		return model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
			Parameters: []model.Parameter{{Name: name, In: "header", Value: value}}}}}
	}
	body := func(ct string) model.Workflow {
		return model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
			RequestBody: &model.RequestBody{ContentType: ct, Payload: "x"}}}}
	}
	apiKey := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItems"}}}
	return []struct {
		name, absent, named string
		wf                  model.Workflow
		spec                string
	}{
		{"parameter name with CRLF", "X-Injected", "X-Key", param("X-Key\r\nX-Injected: yes", "v"), itemSpec},
		{"parameter name with space", "X Key", "X Key", param("X Key", "v"), itemSpec},
		{"parameter name with colon", "X-Key:evil", "X-Key:evil", param("X-Key:evil", "v"), itemSpec},
		{"parameter value with CRLF", "X-Val", "X-Val", param("X-Val", "a\r\nX-Injected: yes"), itemSpec},
		{"parameter value with LF", "X-Val", "X-Val", param("X-Val", "a\nb"), itemSpec},
		{"parameter value with NUL", "X-Val", "X-Val", param("X-Val", "a\x00b"), itemSpec},
		{"apiKey name with CRLF", "X-Injected", "X-Key", apiKey, apiKeySpec("header", "X-Key\r\nX-Injected: yes")},
		{"apiKey name with space", "X Key", "X Key", apiKey, apiKeySpec("header", "X Key")},
		{"contentType with CRLF", "Content-Type", "Content-Type", body("text/plain\r\nX-Injected: yes"), itemSpec},
		{"contentType with NUL", "Content-Type", "Content-Type", body("text/plain\x00"), itemSpec},
	}
}

func TestGenerateLeavesOutHeadersThatAreNotValidHTTP(t *testing.T) {
	for _, c := range hostileHeaderSteps() {
		t.Run(c.name, func(t *testing.T) {
			out, err := Generate(c.wf, map[string]*oasresolver.Source{"src": loadSource(t, c.spec)})
			if err != nil {
				t.Fatal(err)
			}
			notSent := false
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "#") {
					notSent = notSent || (strings.Contains(line, "not sent:") && strings.Contains(line, c.named))
					continue
				}
				if strings.Contains(line, c.absent) {
					t.Errorf("header written to the request: line %q", line)
				}
			}
			if !notSent {
				t.Errorf("no `not sent:` comment names the header %q left out", c.named)
			}
			if parsed, ok := parseHurl(t, out); ok && len(parsed.Entries) == 1 {
				for _, h := range parsed.Entries[0].Request.Headers {
					if strings.Contains(h.Name, c.absent) || strings.ContainsAny(h.Name+h.Value, "\r\n\x00") {
						t.Errorf("Hurl reads header %q: %q", h.Name, h.Value)
					}
				}
			}
			if t.Failed() {
				t.Logf("--- output ---\n%q", out)
			}
		})
	}
}

func builtinSchemeSpec(scheme string) string {
	return `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
security: [ { ` + scheme + `: [] } ]
paths:
  /items:
    get: { operationId: getItems, responses: { "200": { description: ok } } }
components:
  securitySchemes:
    ` + scheme + `: { type: http, scheme: bearer }
`
}

func TestGenerateRenamesVariablesNamedAfterHurlFunctions(t *testing.T) {
	for _, fn := range []string{"newUuid", "newDate", "getEnv"} {
		t.Run("input "+fn, func(t *testing.T) {
			out := mustGenerate(t, model.Workflow{WorkflowID: "wf",
				Inputs: []model.InputProperty{{Name: fn, Type: "string"}},
				Steps: []model.Step{{StepID: "s", OperationID: "getItems",
					Parameters: []model.Parameter{{Name: "X-Id", In: "header", Value: "$inputs." + fn}}}},
			}, map[string]*oasresolver.Source{"src": loadSource(t, builtinSchemeSpec("bearerAuth"))})
			assertNotContains(t, out, "{{"+fn+"}}")
			m := regexp.MustCompile(`(?m)^X-Id: \{\{([A-Za-z_][A-Za-z0-9_]*)\}\}$`).FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("input %s is not sent through a Hurl variable\n--- output ---\n%s", fn, out)
			}
			assertContains(t, out, "#   - "+m[1])
		})
		t.Run("security scheme "+fn, func(t *testing.T) {
			out := mustGenerate(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItems"}}},
				map[string]*oasresolver.Source{"src": loadSource(t, builtinSchemeSpec(fn))})
			assertNotContains(t, out, "{{"+fn+"}}")
			m := regexp.MustCompile(`(?m)^Authorization: Bearer \{\{([A-Za-z_][A-Za-z0-9_]*)\}\}$`).FindStringSubmatch(out)
			if m == nil {
				t.Fatalf("security scheme %s credential is not sent through a Hurl variable\n--- output ---\n%s", fn, out)
			}
			assertContains(t, out, "#   - "+m[1])
		})
	}
}

// Non-string values are sent as the JSON text k6gen sends for them.
func TestGenerateWritesNonStringValuesAsJSON(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem", Parameters: []model.Parameter{
		{Name: "id", In: "path", Value: []any{1, 2}},
		{Name: "sub", In: "path", Value: nil},
		{Name: "X-Map", In: "header", Value: map[string]any{"a": 1, "b": []any{"x"}}},
		{Name: "X-List", In: "header", Value: []any{1, "b"}},
		{Name: "X-Null", In: "header", Value: nil},
		{Name: "X-Small", In: "header", Value: 1e-06},
		{Name: "q", In: "query", Value: map[string]any{"k": "v"}},
		{Name: "c", In: "cookie", Value: 1e-06},
	}}}})
	for _, want := range []string{
		`X-Map: {"a":1,"b":["x"]}` + "\n",
		`X-List: [1,"b"]` + "\n",
		"X-Null: null\n",
		"X-Small: 0.000001\n",
		`q: {"k":"v"}` + "\n",
		"c: 0.000001\n",
	} {
		assertContains(t, out, want)
	}
	for _, goForm := range []string{"map[", "<nil>", "1e-06", "%5B1%202%5D"} {
		assertNotContains(t, out, goForm)
	}
	path, _ := strings.CutPrefix(requestLineOf(out, "GET"), "GET {{baseUrl}}")
	if decoded, err := neturl.PathUnescape(path); err != nil || decoded != "/items/[1,2]/null" {
		t.Errorf("request path %q decodes to %q (%v), want /items/[1,2]/null", path, decoded, err)
	}
}

func TestGenerateKeepsEdgeWhitespaceInValues(t *testing.T) {
	const value = " \tsecret \t"
	for _, c := range []struct {
		location, key string
		step          model.Step
	}{
		{"header", "X-Pad", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "X-Pad", In: "header", Value: value}}}},
		{"query", "q", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "q", In: "query", Value: value}}}},
		{"cookie", "c", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "c", In: "cookie", Value: value}}}},
		{"form", "f", model.Step{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"f": value}}}},
	} {
		t.Run(c.location, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}})
			var line string
			for _, l := range strings.Split(out, "\n") {
				if strings.HasPrefix(l, c.key+": ") {
					line = l
				}
			}
			v, _ := strings.CutPrefix(line, c.key+": ")
			if v == "" || strings.ContainsAny(v[:1], " \t") || strings.ContainsAny(v[len(v)-1:], " \t") {
				t.Errorf("%s line %q: Hurl trims the edge spaces and tabs of %q, want them escaped", c.location, line, value)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			req := parsed.Entries[0].Request
			for _, kv := range map[string][]hurlKeyValue{"header": req.Headers, "query": req.QueryStringParams, "cookie": req.Cookies, "form": req.FormParams}[c.location] {
				if kv.Name == c.key && kv.Value != value {
					t.Errorf("Hurl reads %s value %q, want %q", c.location, kv.Value, value)
				}
			}
		})
	}
}

func TestGenerateEscapesBackspaceAndFormFeedInOnelineBodies(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "s", OperationID: "getItem", RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: "a ``` b\bc\fd"}},
	}})
	if strings.ContainsAny(out, "\b\f") {
		t.Errorf("raw backspace or form feed written to the oneline body, hurlfmt fails on it\n--- output ---\n%q", out)
	}
}

func TestGenerateAppliesReplacementsToJSONTextPayloads(t *testing.T) {
	src := map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}
	step := func(payload string) model.Workflow {
		return model.Workflow{WorkflowID: "wf",
			Inputs: []model.InputProperty{{Name: "n", Type: "integer"}},
			Steps: []model.Step{{StepID: "c", OperationID: "createThing", RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      payload,
				Replacements: []model.Replacement{{Target: "/a", Value: "$inputs.n"}},
			}}}}
	}
	t.Run("valid JSON text", func(t *testing.T) {
		out := mustGenerate(t, step(`{"a": 1}`), src)
		assertHurlParses(t, out)
		assertContains(t, out, "{{n}}")
		for _, line := range strings.Split(out, "\n") {
			if !strings.HasPrefix(line, "#") && strings.Contains(line, "$inputs.n") {
				t.Errorf("replacement shipped as the literal expression: line %q", line)
			}
		}
	})
	t.Run("invalid JSON text", func(t *testing.T) {
		out := mustGenerate(t, step(`{"a": 1`), src)
		assertContains(t, out, "# warning:")
	})
}

func TestGenerateKeepsUnfilledPathPlaceholdersAsWritten(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem"}}})
	assertContains(t, out, "\nGET {{baseUrl}}/items/{id}/{sub}\n")
}

func TestGenerateSendsDerivedContentTypeWhenTheDeclaredOneIsLeftOut(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
		Parameters:  []model.Parameter{{Name: "Content-Type", In: "header", Value: "text/plain\r\nX-Injected: yes"}},
		RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"a": 1}},
	}}})
	assertContains(t, out, "\nContent-Type: application/json\n")
	assertNotContains(t, out, "\nContent-Type: text/plain")
}

func TestGenerateTreatsCompactAndSpacedJSONTextPayloadsAlike(t *testing.T) {
	src := map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}
	gen := func(payload string) string {
		return mustGenerate(t, model.Workflow{WorkflowID: "wf",
			Inputs: []model.InputProperty{{Name: "x", Type: "string"}},
			Steps: []model.Step{{StepID: "c", OperationID: "createThing", RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      payload,
				Replacements: []model.Replacement{{Target: "/a", Value: "$inputs.x"}},
			}}}}, src)
	}
	compact, spaced := gen(`{"a":"$inputs.x"}`), gen(`{ "a": "$inputs.x" }`)
	assertContains(t, spaced, "{{x}}")
	if compact != spaced {
		t.Errorf("compact and spaced JSON text payloads differ\n--- compact ---\n%s\n--- spaced ---\n%s", compact, spaced)
	}
}

// A literal '{' before the path placeholder must not merge with the
// {{x}} template into a "{{{" Hurl cannot parse. A trailing "}}}" parses
// (hurl 8.1.0 sends "1}b"), so that case only guards the parse.
func TestGenerateKeepsLiteralBracesBesidePathTemplates(t *testing.T) {
	for _, key := range []string{"/a{{id}", "/{id}}b"} {
		t.Run(key, func(t *testing.T) {
			out := mustGenerate(t, model.Workflow{WorkflowID: "wf",
				Inputs: []model.InputProperty{{Name: "x", Type: "string"}},
				Steps: []model.Step{{StepID: "s", OperationID: "getOdd", Parameters: []model.Parameter{
					{Name: "id", In: "path", Value: "$inputs.x"},
				}}}}, map[string]*oasresolver.Source{"keys": loadSource(t, pathKeySpec(key))})
			line := requestLineOf(out, "GET")
			if !strings.Contains(line, "{{x}}") || strings.Contains(line, "{{{") {
				t.Errorf("request line %q: want the input x as {{x}} and the literal '{' escaped", line)
			}
			parsed, ok := parseHurl(t, out)
			if !ok {
				return
			}
			if len(parsed.Entries) != 1 {
				t.Fatalf("got %d Hurl entries, want 1\n--- output ---\n%s", len(parsed.Entries), out)
			}
			if u := parsed.Entries[0].Request.URL; !strings.Contains(u, "{{x}}") {
				t.Errorf("Hurl reads URL %q, want the input x to fill the path", u)
			}
		})
	}
}

// runHurlAgainst runs the generated file with hurl against a local
// server, y bound to "Y", and returns what fn read from each request.
// ok=false when hurl is missing.
func runHurlAgainst(t *testing.T, out string, fn func(r *http.Request) string) ([]string, bool) {
	t.Helper()
	bin, err := exec.LookPath("hurl")
	if err != nil {
		t.Log("hurl not on PATH, run check skipped")
		return nil, false
	}
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, fn(r))
		mu.Unlock()
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "run.hurl")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command(bin, "--no-output", "--variable", "baseUrl="+srv.URL, "--variable", "y=Y", path).CombinedOutput(); err != nil {
		t.Errorf("hurl run: %v\n%s", err, msg)
	}
	mu.Lock()
	defer mu.Unlock()
	return got, true
}

func TestGenerateKeepsLiteralTemplatesInParameterValuesLiteral(t *testing.T) {
	const value = "lit {{z}} {$inputs.y}"
	const sent = "lit {{z}} Y"
	inputs := []model.InputProperty{{Name: "y", Type: "string"}}
	cookieValue := func(r *http.Request) string {
		v, _ := strings.CutPrefix(r.Header.Get("Cookie"), "c=")
		return v
	}
	for _, c := range []struct {
		location string
		step     model.Step
		read     func(r *http.Request) string
	}{
		{"header", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "X-H", In: "header", Value: value}}},
			func(r *http.Request) string { return r.Header.Get("X-H") }},
		{"query", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "q", In: "query", Value: value}}},
			func(r *http.Request) string { return r.URL.Query().Get("q") }},
		{"cookie", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "c", In: "cookie", Value: value}}},
			cookieValue},
		{"form", model.Step{StepID: "s", OperationID: "postItem", RequestBody: &model.RequestBody{Payload: map[string]any{"f": value}}},
			func(r *http.Request) string { return r.PostFormValue("f") }},
		{"querystring", model.Step{StepID: "s", OperationID: "postItem", Parameters: []model.Parameter{{Name: "raw", In: "querystring", Value: "q=" + value}}},
			func(r *http.Request) string { return r.URL.Query().Get("q") }},
		{"path", model.Step{StepID: "s", OperationID: "getItem", Parameters: []model.Parameter{
			{Name: "id", In: "path", Value: value}, {Name: "sub", In: "path", Value: "s"}}},
			func(r *http.Request) string {
				return strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/items/"), "/s")
			}},
	} {
		t.Run(c.location, func(t *testing.T) {
			out := mustGenerate(t, model.Workflow{WorkflowID: "wf", Inputs: inputs, Steps: []model.Step{c.step}},
				map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			live := false
			for _, line := range strings.Split(out, "\n") {
				if strings.HasPrefix(line, "#") {
					continue
				}
				if strings.Contains(line, "{{z}}") {
					t.Errorf("literal {{z}} written as a live Hurl template: line %q", line)
				}
				live = live || strings.Contains(line, "{{y}}")
			}
			if !live {
				t.Errorf("the $inputs.y expression is not the {{y}} template")
			}
			assertHurlParses(t, out)
			got, ok := runHurlAgainst(t, out, c.read)
			if !ok {
				return
			}
			if len(got) != 1 || got[0] != sent {
				t.Errorf("server received %s values %q, want [%q]", c.location, got, sent)
			}
			if t.Failed() {
				t.Logf("--- output ---\n%s", out)
			}
		})
	}
}

// matchesAgainstSample runs the generated file with hurl against a local
// server whose X-Id header and body are both sample; it reports whether
// every assert passed. ok=false when hurl is missing.
func matchesAgainstSample(t *testing.T, out, sample string) (passed, ok bool) {
	t.Helper()
	bin, err := exec.LookPath("hurl")
	if err != nil {
		t.Log("hurl not on PATH, run check skipped")
		return false, false
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Id", sample)
		_, _ = w.Write([]byte(sample))
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "run.hurl")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	msg, err := exec.Command(bin, "--no-output", "--variable", "baseUrl="+srv.URL, path).CombinedOutput()
	if err != nil {
		t.Logf("hurl run: %v\n%s", err, msg)
	}
	return err == nil, true
}

// bodyMatches is the expected assert line for a body pattern written as is.
func bodyMatches(pattern string) string {
	return "^" + regexp.QuoteMeta("body matches /"+pattern+"/") + "$"
}

// Patterns are only asserted when Hurl's Rust regex reads them as Go's
// RE2 does; control characters are written as \x{..} escapes.
func TestGenerateDegradesRegexCriteriaHurlCannotReadToComments(t *testing.T) {
	for _, c := range []struct {
		name, context, pattern string
		// assertRe matches the expected `matches` line; "" means the
		// criterion must stay a `# not checked:` comment.
		assertRe string
		// sample is a header and body value the assert must match at run time.
		sample string
	}{
		{"plain header pattern", "$response.header.X-Id", "^[a-z]+-[0-9]+$", `^header "X-Id" matches /\^\[a-z\]\+-\[0-9\]\+\$/$`, "ab-12"},
		{"plain body pattern", "$response.body", "^ok", `^body matches /\^ok/$`, "ok"},
		{"header control character", "$response.header.X-Id", "a\x01b", `^header "X-Id" matches /a\\x\{0*1\}b/$`, "a\x01b"},
		{"body tab", "$response.body", "a\tb", `^body matches /a\\x\{0*9\}b/$`, "a\tb"},
		{"body newline", "$response.body", "a\nb", `(?i)^body matches /a\\x\{0*a\}b/$`, "a\nb"},
		{"escaped brace", "$response.body", `\{`, `^body matches /\\\{/$`, "{"},
		{"brace in class", "$response.body", "[{]", `^body matches /\[\{\]/$`, "{"},
		{"exact repetition", "$response.body", "a{2}", `^body matches /a\{2\}/$`, "aa"},
		{"open repetition", "$response.body", "a{2,}", `^body matches /a\{2,\}/$`, "aaa"},
		{"bounded repetition", "$response.body", "a{2,3}", `^body matches /a\{2,3\}/$`, "aaa"},
		{"POSIX class", "$response.body", "[[:alpha:]]", bodyMatches("[[:alpha:]]"), "a"},
		{"escaped bracket in class", "$response.body", `[\[]`, bodyMatches(`[\[]`), "["},
		{"Unicode letter class", "$response.body", `^\p{L}+$`, bodyMatches(`^\p{L}+$`), "été"},
		{"hex escape with braces", "$response.body", `\x{e9}`, bodyMatches(`\x{e9}`), "é"},
		{"negated Unicode script", "$response.body", `\P{Greek}`, bodyMatches(`\P{Greek}`), "a"},
		{"bracket in class", "$response.body", "[[]", "", ""},
		{"bracket in class between letters", "$response.body", "a[[]b", "", ""},
		{"quoted literal", "$response.body", `\Qa.b\E`, "", ""},
		{"leading bracket in class with brace", "$response.body", "[]{]", bodyMatches("[]{]"), "]"},
		{"negated leading bracket in class", "$response.body", "[^]x]", bodyMatches("[^]x]"), "a"},
		{"leading bracket class then open bracket", "$response.body", "[][]", "", ""},
		{"leading bracket class with nested open bracket", "$response.body", "[]a[]", "", ""},
		{"negated leading bracket class then open bracket", "$response.body", "[^][]", "", ""},
		{"header baseUrl template", "$response.header.X-Id", "{{baseUrl}}", "", ""},
		{"body unknown template", "$response.body", "a{{x}}b", "", ""},
		{"status template", "$statusCode", "{{2}}", "", ""},
		{"body pointer template", "$response.body#/a", "^{{x}}$", "", ""},
		{"literal brace word", "$response.body", "a{x}", "", ""},
		{"lone open brace", "$response.body", "{", "", ""},
		{"trailing open brace", "$response.body", "a{", "", ""},
		{"unclosed repetition", "$response.body", "a{1", "", ""},
		{"braced word", "$response.body", "{a}", "", ""},
		{"repetition without minimum", "$response.body", "x{,2}", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := regexp.Compile(c.pattern); err != nil {
				t.Fatalf("fixture %q is not a valid RE2 pattern: %v", c.pattern, err)
			}
			out := mustGenerate(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "s", OperationID: "postItem", SuccessCriteria: []model.SuccessCriterion{
					{Context: c.context, Type: "regex", Condition: c.pattern},
				}},
			}}, map[string]*oasresolver.Source{"items": loadSource(t, itemSpec)})
			var matchLines []string
			for _, line := range strings.Split(out, "\n") {
				if !strings.HasPrefix(line, "#") && strings.Contains(line, " matches ") {
					matchLines = append(matchLines, line)
				}
			}
			if c.assertRe != "" {
				if len(matchLines) != 1 || !regexp.MustCompile(c.assertRe).MatchString(matchLines[0]) {
					t.Errorf("pattern %q: matches lines %q, want one matching %s", c.pattern, matchLines, c.assertRe)
				}
			} else {
				if len(matchLines) != 0 {
					t.Errorf("pattern %q emitted as matches assert(s) %q, want a comment", c.pattern, matchLines)
				}
				if !strings.Contains(out, "# not checked: ") {
					t.Errorf("no `# not checked:` comment for pattern %q", c.pattern)
				}
			}
			if bin, err := exec.LookPath("hurlfmt"); err == nil {
				path := filepath.Join(t.TempDir(), "gen.hurl")
				if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
					t.Fatal(err)
				}
				// --check exits 3 on mere reformatting, 2 on a parse error.
				msg, err := exec.Command(bin, "--check", path).CombinedOutput()
				var exit *exec.ExitError
				if errors.As(err, &exit) && exit.ExitCode() == 2 {
					t.Errorf("hurlfmt --check rejects the file:\n%s", msg)
				}
			}
			if c.assertRe != "" && c.sample != "" && !t.Failed() {
				if passed, ok := matchesAgainstSample(t, out, c.sample); ok && !passed {
					t.Errorf("assert does not match the sample %q at run time", c.sample)
				}
			}
			if t.Failed() {
				t.Logf("--- output ---\n%q", out)
			}
		})
	}
}
