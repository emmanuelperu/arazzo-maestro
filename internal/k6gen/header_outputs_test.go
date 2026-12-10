package k6gen

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

type sentRequest struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Body    string            `json:"body"`
	Headers map[string]string `json:"headers"`
}

// runWithResponseHeaders runs the default function of a generated script
// once in node, with k6 stubbed: every request answers 200 with the given
// response headers, written as k6 exposes them (Go canonical names, e.g.
// "Etag"). It returns every request the iteration sent.
func runWithResponseHeaders(t *testing.T, script string, headers map[string]string) []sentRequest {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	resHeaders, err := json.Marshal(headers)
	if err != nil {
		t.Fatal(err)
	}
	stub := `const __ENV = {};
const __requests = [];
const __headers = ` + string(resHeaders) + `;
const http = {
  request(method, url, body, params) {
    __requests.push({
      method, url,
      body: body == null ? "" : typeof body === "string" ? body : JSON.stringify(body),
      headers: Object.fromEntries(Object.entries((params && params.headers) || {}).map(([k, v]) => [k, String(v)])),
    });
    return { status: 200, headers: { ...__headers }, body: "{}", json() { return undefined; } };
  },
};
function check() { return true; }
function sleep() {}
`
	body := k6ImportLine.ReplaceAllString(script, "")
	body = strings.Replace(body, "export const options", "const options", 1)
	body = strings.Replace(body, "export default function ()", "function __iteration()", 1)
	full := stub + body + "\n__iteration();\nprocess.stdout.write(JSON.stringify(__requests));\n"
	path := filepath.Join(t.TempDir(), "iteration.mjs")
	if err := os.WriteFile(path, []byte(full), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n--- script ---\n%s", err, out, full)
	}
	var requests []sentRequest
	if err := json.Unmarshal(out, &requests); err != nil {
		t.Fatalf("decode requests %q: %v", out, err)
	}
	return requests
}

// codeLines drops the comment lines of a generated script.
func codeLines(out string) string {
	var lines []string
	for line := range strings.SplitSeq(out, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "//") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

func TestGenerateCapturesResponseHeaderOutputs(t *testing.T) {
	tests := []struct {
		name, expression string
		response         map[string]string
		want             string
	}{
		{"same case", "$response.header.X-Request-Id", map[string]string{"X-Request-Id": "r-42"}, "r-42"},
		{"lower-case output", "$response.header.location", map[string]string{"Location": "/orders/o1"}, "/orders/o1"},
		{"canonicalised response name", "$response.header.ETag", map[string]string{"Etag": `"v1"`}, `"v1"`},
		{"upper-case output", "$response.header.X-RATE-LIMIT", map[string]string{"x-rate-limit": "100"}, "100"},
		{"token punctuation", "$response.header.X!#$%&'*+.^_`|~1", map[string]string{"X!#$%&'*+.^_`|~1": "odd"}, "odd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "createOrder", Outputs: []model.OutputEntry{{Name: "o", Expression: tt.expression}}},
				{StepID: "b", OperationID: "listProducts", Parameters: []model.Parameter{{Name: "X-Got", In: "header", Value: "$steps.a.outputs.o"}}},
			}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			assertValidJS(t, out)
			assertNotContains(t, out, "unsupported")
			assertNotContains(t, out, "const a_o = null")
			reqs := runWithResponseHeaders(t, out, tt.response)
			if len(reqs) != 2 {
				t.Fatalf("%d requests, want 2\n%s", len(reqs), out)
			}
			if got := reqs[1].Headers["X-Got"]; got != tt.want {
				t.Errorf("X-Got = %q, want %q\n--- output ---\n%s", got, tt.want, out)
			}
		})
	}
}

func TestGenerateChainsResponseHeaderOutputsToLaterSteps(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "create", OperationID: "createOrder", Outputs: []model.OutputEntry{
			{Name: "reqId", Expression: "$response.header.X-Request-Id"},
			{Name: "loc", Expression: "$response.header.Location"},
			{Name: "etag", Expression: "$response.header.ETag"},
		}},
		{StepID: "get", OperationID: "getProduct",
			Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "$steps.create.outputs.reqId"},
				{Name: "next", In: "query", Value: "$steps.create.outputs.loc"},
				{Name: "If-Match", In: "header", Value: "$steps.create.outputs.etag"},
				{Name: "X-Trace", In: "header", Value: "req-{$steps.create.outputs.reqId}"},
			},
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{
				"ref":  "$steps.create.outputs.reqId",
				"note": "at {$steps.create.outputs.loc}",
			}},
		},
	}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertValidJS(t, out)
	assertNotContains(t, out, "unsupported")
	assertNotContains(t, codeLines(out), "$steps.")

	reqs := runWithResponseHeaders(t, out, map[string]string{
		"X-Request-Id": "r-42", "Location": "/orders/o1", "Etag": `"v1"`,
	})
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2\n%s", len(reqs), out)
	}
	got := reqs[1]
	if want := "https://api.shop.test/products/r-42?next=%2Forders%2Fo1"; got.URL != want {
		t.Errorf("URL = %q, want %q", got.URL, want)
	}
	if want := `"v1"`; got.Headers["If-Match"] != want {
		t.Errorf("If-Match = %q, want %q", got.Headers["If-Match"], want)
	}
	if want := "req-r-42"; got.Headers["X-Trace"] != want {
		t.Errorf("X-Trace = %q, want %q", got.Headers["X-Trace"], want)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(got.Body), &sent); err != nil {
		t.Fatalf("body %q is not JSON: %v", got.Body, err)
	}
	if sent["ref"] != "r-42" || sent["note"] != "at /orders/o1" {
		t.Errorf("body = %s, want ref r-42 and note \"at /orders/o1\"", got.Body)
	}
	if t.Failed() {
		t.Logf("--- output ---\n%s", out)
	}
}

func TestGenerateKeepsUntranslatableHeaderOutputsUnsupported(t *testing.T) {
	tests := []struct {
		name   string
		output model.OutputEntry
	}{
		{"empty header name", model.OutputEntry{Name: "o", Expression: "$response.header."}},
		{"space in name", model.OutputEntry{Name: "o", Expression: "$response.header.X Request"}},
		{"colon in name", model.OutputEntry{Name: "o", Expression: "$response.header.X:Y"}},
		{"slash in name", model.OutputEntry{Name: "o", Expression: "$response.header.Location#/a"}},
		{"parentheses in name", model.OutputEntry{Name: "o", Expression: "$response.header.X(1)"}},
		{"braces in name", model.OutputEntry{Name: "o", Expression: "$response.header.X{{y}}"}},
		{"quote in name", model.OutputEntry{Name: "o", Expression: `$response.header.X"Y`}},
		{"backslash in name", model.OutputEntry{Name: "o", Expression: `$response.header.X\Y`}},
		{"newline in name", model.OutputEntry{Name: "o", Expression: "$response.header.X\n} throw ("}},
		{"non-ASCII name", model.OutputEntry{Name: "o", Expression: "$response.header.X-Réf"}},
		{"jsonpath selector", model.OutputEntry{Name: "o", Context: "$response.header.Location", Selector: "$.a", SelectorType: "jsonpath"}},
		{"jsonpointer selector", model.OutputEntry{Name: "o", Context: "$response.header.Location", Selector: "/a", SelectorType: "jsonpointer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "createOrder", Outputs: []model.OutputEntry{tt.output}},
			}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			assertValidJS(t, out)
			assertContains(t, out, "const a_o = null; // unsupported: ")
		})
	}
}

func TestGenerateHeaderOutputsSurviveHostileNames(t *testing.T) {
	outputs := []model.OutputEntry{
		{Name: "default", Expression: "$response.header.X-A"},
		{Name: "b_c", Expression: "$response.header.X-B"},
		{Name: "check", Expression: "$response.header.X-C"},
		{Name: "aRes", Expression: "$response.header.X-D"},
		{Name: "x-y", Expression: "$response.header.X-E"},
		{Name: "x_y", Expression: "$response.header.X-F"},
		{Name: "tick", Expression: "$response.header.X-`#'$|"},
		{Name: "q\"uote", Expression: "$response.header.X-G"},
		{Name: "nl\n} throw (", Expression: "$response.header.X-H"},
		{Name: "{{tpl}}`", Expression: "$response.header.X-I"},
		{Name: "é\\", Expression: "$response.header.X-J"},
	}
	response := map[string]string{
		"X-A": "va", "X-B": "vb", "X-C": "vc", "X-D": "vd", "X-E": "ve", "X-F": "vf",
		"X-`#'$|": "vtick", "X-G": "vg", "X-H": "vh", "X-I": "vi", "X-J": "vj", "X-Other": "vother",
	}
	// Each resolvable reference must read its own output: "x-y" and "x_y"
	// sanitise alike, and "a" + "b_c" collides with "a_b" + "c".
	uses := []struct{ header, ref, want string }{
		{"X-Use-Default", "$steps.a.outputs.default", "va"},
		{"X-Use-BC", "$steps.a.outputs.b_c", "vb"},
		{"X-Use-Check", "$steps.a.outputs.check", "vc"},
		{"X-Use-ARes", "$steps.a.outputs.aRes", "vd"},
		{"X-Use-Dash", "$steps.a.outputs.x-y", "ve"},
		{"X-Use-Under", "$steps.a.outputs.x_y", "vf"},
		{"X-Use-Tick", "$steps.a.outputs.tick", "vtick"},
		{"X-Use-Other", "$steps.a_b.outputs.c", "vother"},
	}
	var params []model.Parameter
	for _, u := range uses {
		params = append(params, model.Parameter{Name: u.header, In: "header", Value: u.ref})
	}
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "createOrder", Outputs: outputs},
		{StepID: "a_b", OperationID: "createOrder", Outputs: []model.OutputEntry{{Name: "c", Expression: "$response.header.X-Other"}}},
		{StepID: "z", OperationID: "listProducts", Parameters: params},
	}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertValidJS(t, out)
	assertNotContains(t, out, "unsupported")

	reqs := runWithResponseHeaders(t, out, response)
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3\n%s", len(reqs), out)
	}
	for _, u := range uses {
		if got := reqs[2].Headers[u.header]; got != u.want {
			t.Errorf("%s = %q, want %q (%s)", u.header, got, u.want, u.ref)
		}
	}
	if t.Failed() {
		t.Logf("--- output ---\n%s", out)
	}
}

var helperFuncs = []string{"bodyAt", "headerOf", "sameText", "asNumber", "matchesRe"}

func assertHelpers(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, h := range helperFuncs {
		decl := "function " + h + "("
		if slices.Contains(want, h) {
			assertContains(t, out, decl)
		} else {
			assertNotContains(t, out, decl)
		}
	}
}

func TestGenerateEmitsOnlyHeaderOfForAHeaderCaptureAlone(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "createOrder", Outputs: []model.OutputEntry{{Name: "loc", Expression: "$response.header.Location"}}},
	}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertValidJS(t, out)
	assertHelpers(t, out, "headerOf")
}

func TestGenerateEmitsNoHelperForUntranslatableOutputsNamingOne(t *testing.T) {
	tests := []struct{ name, expression string }{
		{"header name calling headerOf", "$response.header.headerOf(x)"},
		{"url calling matchesRe", "$url.matchesRe(1)"},
		{"unknown source calling bodyAt", "$unknown.bodyAt(r)"},
		{"unknown source calling sameText", "$unknown.sameText(v, s)"},
		{"unknown source calling asNumber", "$unknown.asNumber(1)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "createOrder", Outputs: []model.OutputEntry{{Name: "o", Expression: tt.expression}}},
			}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			assertValidJS(t, out)
			assertContains(t, out, "const a_o = null; // unsupported: ")
			assertHelpers(t, out)
		})
	}
}

func TestGenerateEmitsNoHeaderOfForOutputsOfStepsWithoutRequest(t *testing.T) {
	headerOutput := []model.OutputEntry{{Name: "foo", Expression: "$response.header.X-Foo"}}
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "delegate", WorkflowID: "other", Outputs: headerOutput},
		{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/orderConfirmed", Action: "receive", Outputs: headerOutput},
		{StepID: "list", OperationID: "listProducts"},
	}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertValidJS(t, out)
	assertNotContains(t, out, "const delegate_foo")
	assertNotContains(t, out, "const confirm_foo")
	assertHelpers(t, out)
}
