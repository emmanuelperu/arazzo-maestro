package k6gen

import (
	"encoding/json"
	"fmt"
	neturl "net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

const hostileSpec = `
openapi: "3.1.0"
info: { title: Hostile, version: "1.0.0" }
paths:
  /items/{a}/{b}:
    get:
      operationId: getItem
      responses: { "200": { description: ok } }
  "/odd` + "`" + `${x}/{id}":
    get:
      operationId: getOdd
      responses: { "200": { description: ok } }
  /forms:
    post:
      operationId: postForm
      responses: { "200": { description: ok } }
`

func hostileSources(t *testing.T) map[string]*oasresolver.Source {
	t.Helper()
	return map[string]*oasresolver.Source{"h": loadSource(t, hostileSpec)}
}

// evalPredicate runs the check predicate generated for cond in node
// against a fake k6 response, so the criterion's meaning is tested, not
// only its text. json(path) follows plain dot paths, enough for the
// fixtures here.
func evalPredicate(t *testing.T, cond, response string) bool {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	pred, ok := criterionPredicate(model.SuccessCriterion{Condition: cond})
	if !ok {
		t.Fatalf("%q is not translated", cond)
	}
	var helpers strings.Builder
	for _, h := range criteriaHelpers {
		helpers.WriteString(h.src + "\n")
	}
	script := helpers.String() + `
function res(status, headers, body) {
  return { status, headers, body, json(p) {
    const v = JSON.parse(this.body);
    return p === undefined ? v : p.split(".").reduce((o, k) => (o == null ? undefined : o[k]), v);
  } };
}
const r = ` + response + `;
process.stdout.write(String(` + pred + `));
`
	path := filepath.Join(t.TempDir(), "eval.js")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n--- script ---\n%s", err, out, script)
	}
	return string(out) == "true"
}

func TestPredicateSemantics(t *testing.T) {
	tests := []struct {
		cond, response string
		want           bool
	}{
		{"$response.header.X-Rate-Limit == 100", `res(200, {"X-Rate-Limit": "100"}, "")`, true},
		{"$response.header.X-Rate-Limit != 100", `res(200, {"X-Rate-Limit": "100"}, "")`, false},
		{"$response.header.X-Rate-Limit != 100", `res(200, {"X-Rate-Limit": "99"}, "")`, true},
		{"$response.header.X-Rate-Limit != 100", `res(200, {}, "")`, false},
		{"$response.header.X-Flag == true", `res(200, {"x-flag": "TRUE"}, "")`, true},
		{"$response.header.X-Flag != false", `res(200, {"X-Flag": "true"}, "")`, true},
		{"$response.body#/status != 'failed'", `res(200, {}, "not json")`, false},
		{"$response.body#/status != 'failed'", `res(200, {}, "{}")`, false},
		{"$response.body#/status != 'failed'", `res(200, {}, "{\"status\":\"ok\"}")`, true},
		{"$response.body#/status != 'failed'", `res(200, {}, "{\"status\":\"FAILED\"}")`, false},
		{"$response.body#/paid != true", `res(200, {}, "{}")`, false},
		{"$response.body#/paid != true", `res(200, {}, "{\"paid\":false}")`, true},
		{"$response.body == 'OK'", `res(200, {}, "ok")`, true},
		{"$response.body != 'OK'", `res(200, {}, "KO")`, true},
		{"$response.body != 'OK'", `res(200, {}, "OK")`, false},
		{"$response.body#/ == 'x'", `res(200, {}, "{\"\":\"x\"}")`, true},
		{"$response.body#/ == 'x'", `res(200, {}, "\"x\"")`, false},
		{"$response.body#/a/ == 3", `res(200, {}, "{\"a\":{\"\":3}}")`, true},
		{"$response.body != null", `res(200, {}, "{}")`, true},
	}
	for _, tt := range tests {
		t.Run(tt.cond+" on "+tt.response, func(t *testing.T) {
			if got := evalPredicate(t, tt.cond, tt.response); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestGenerateEncodesURLValuesInOnePass(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "id", Type: "string"}},
		Steps: []model.Step{
			{StepID: "item", OperationID: "getItem", Parameters: []model.Parameter{
				{Name: "a", In: "path", Value: "{b}"},
				{Name: "b", In: "path", Value: "x y/z"},
				{Name: "my key", In: "query", Value: "a&b=c#d`${x}\\"},
				{Name: "n", In: "query", Value: map[string]any{"k": "v"}},
				{Name: "e", In: "query", Value: "pre-{$inputs.id}"},
			}},
			{StepID: "odd", OperationID: "getOdd", Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "$inputs.id"},
			}},
			{StepID: "ghost", OperationID: "nope`${evil}\\"},
		},
	}
	out := gen(t, wf, hostileSources(t), defaultOpts())
	assertContains(t, out, "`${BASE_URL}/items/%7Bb%7D/x%20y%2Fz?my%20key=a%26b%3Dc%23d%60%24%7Bx%7D%5C&n=%7B%22k%22%3A%22v%22%7D&e=pre-${encodeURIComponent(id)}`")
	assertContains(t, out, "`${BASE_URL}/odd\\`\\${x}/${encodeURIComponent(id)}`")
	assertContains(t, out, "`${BASE_URL}/__unresolved__/nope\\`\\${evil}\\\\`")
	assertValidJS(t, out)
}

func TestGenerateHeaderAndCookieValuesAreJSStrings(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "list", OperationID: "listProducts",
		Parameters: []model.Parameter{
			{Name: "X-Nil", In: "header", Value: nil},
			{Name: "X-Map", In: "header", Value: map[string]any{"a": 1}},
			{Name: "X-List", In: "header", Value: []any{1, "b"}},
			{Name: "c", In: "cookie", Value: map[string]any{"a": true}},
		},
	}}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `"X-Nil": "null", "X-Map": "{\"a\":1}", "X-List": "[1,\"b\"]"`)
	assertContains(t, out, `cookies: { "c": "{\"a\":true}" }`)
	assertNotContains(t, out, "map[")
	assertValidJS(t, out)
}

func TestGenerateEscapesEveryGJSONPunctuation(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "list", OperationID: "listProducts",
		Outputs: []model.OutputEntry{
			{Name: "id", Expression: "$response.body#/@id"},
			{Name: "odd", Expression: "$response.body#/a{b}[c]:d,e/x_y-z"},
		},
	}}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `listRes.json("\\@id")`)
	assertContains(t, out, `listRes.json("a\\{b\\}\\[c\\]\\:d\\,e.x_y-z")`)
}

func TestGenerateFormBodyIsPassedAsObject(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "send", OperationID: "postForm",
		RequestBody: &model.RequestBody{
			ContentType: "Application/X-WWW-Form-Urlencoded; charset=utf-8",
			Payload:     map[string]any{"user": "ada", "age": 36},
		},
	}}}
	out := gen(t, wf, hostileSources(t), defaultOpts())
	assertContains(t, out, "http.request('POST', `${BASE_URL}/forms`, sendBody,")
	assertNotContains(t, out, "JSON.stringify")
	assertValidJS(t, out)
}

func TestGenerateInputsCoerceTypedEnvValues(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Inputs: []model.InputProperty{
		{Name: "name", Type: "string", Default: "ada"},
		{Name: "qty", Type: "integer", Default: 5},
		{Name: "ratio", Type: "number"},
		{Name: "flag", Type: "boolean", Default: false},
	}}
	out := gen(t, wf, nil, defaultOpts())
	assertContains(t, out, `const name = __ENV["name"] ?? "ada";`)
	assertContains(t, out, `const qty = __ENV["qty"] === undefined ? 5 : Number(__ENV["qty"]);`)
	assertContains(t, out, `const ratio = __ENV["ratio"] === undefined ? '' : Number(__ENV["ratio"]);`)
	assertContains(t, out, `const flag = __ENV["flag"] === undefined ? false : __ENV["flag"] === "true";`)
	assertValidJS(t, out)
}

func TestGenerateMultiLineTextStaysInComments(t *testing.T) {
	breakout := "first\n} throw (\r} oops ( } again ("
	wf := model.Workflow{
		WorkflowID: "wf",
		Summary:    breakout,
		Steps: []model.Step{{
			StepID: "send", OperationID: "createOrder", Description: breakout,
			SuccessCriteria: []model.SuccessCriterion{{Condition: breakout}},
			OnFailure:       []model.FailureAction{{Name: "poll", Type: "retry", RetryLimit: 1, RetryLimitSet: true, Criteria: []model.SuccessCriterion{{Condition: breakout}}}},
			RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      map[string]any{"a": 1},
				Replacements: []model.Replacement{{Target: "/a\n} (", Value: 2}},
			},
			Outputs: []model.OutputEntry{{Name: "o", Expression: "$weird\n} ("}},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// first\n// } throw (\n// } oops (\n// } again (\n")
	assertContains(t, out, "  // not checked: first\n  // } throw (")
	assertValidJS(t, out)
}

func TestGenerateRegexWithPOSIXClassStaysComment(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "s", OperationID: "listProducts",
		SuccessCriteria: []model.SuccessCriterion{{Condition: "^[[:digit:]]+$", Context: "$response.body", Type: "regex"}},
	}}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// not checked: ")
	assertNotContains(t, out, "function matchesRe")
}

func TestGenerateEmitsOnlyUsedHelpers(t *testing.T) {
	tests := []struct {
		name     string
		crit     model.SuccessCriterion
		want     []string
		unwanted []string
	}{
		{"status regex", model.SuccessCriterion{Condition: "^2", Context: "$statusCode", Type: "regex"},
			[]string{"function matchesRe"}, []string{"function bodyAt", "function headerOf", "function sameText", "function asNumber", "Response helpers"}},
		{"header text", model.SuccessCriterion{Condition: "$response.header.X == 'a'"},
			[]string{"function headerOf", "function sameText"}, []string{"function bodyAt", "function asNumber", "function matchesRe"}},
		{"bare status", model.SuccessCriterion{Condition: "$statusCode == 200"},
			nil, []string{"Response helpers", "function matchesRe"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{tt.crit}}}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			for _, u := range tt.unwanted {
				assertNotContains(t, out, u)
			}
			assertValidJS(t, out)
		})
	}
}

func TestGenerateOmitsHelpersOfDroppedRetryCriteria(t *testing.T) {
	headerCrit := model.SuccessCriterion{Condition: "$response.header.X == 'a'"}
	tests := []struct {
		name string
		step model.Step
	}{
		{"one retry criterion untranslatable", model.Step{StepID: "s", OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
			OnFailure: []model.FailureAction{{Type: "retry", RetryLimit: 2, RetryLimitSet: true,
				Criteria: []model.SuccessCriterion{headerCrit, {Condition: "$statusCode == 500 || $statusCode == 503"}}}}}},
		{"no checked criterion, so no polling loop", model.Step{StepID: "s", OperationID: "listProducts",
			OnFailure: []model.FailureAction{{Type: "retry", RetryLimit: 2, RetryLimitSet: true,
				Criteria: []model.SuccessCriterion{headerCrit}}}}},
		{"retry limit zero", model.Step{StepID: "s", OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
			OnFailure: []model.FailureAction{{Type: "retry", RetryLimitSet: true,
				Criteria: []model.SuccessCriterion{headerCrit}}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{tt.step}}, shopSources(t), defaultOpts())
			assertNotContains(t, out, "function headerOf")
			assertNotContains(t, out, "function sameText")
			assertValidJS(t, out)
		})
	}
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
			out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{c.step}}, hostileSources(t), defaultOpts())
			if c.warningName == "" {
				assertNotContains(t, out, "// warning")
				return
			}
			assertWarningNames(t, out, c.warningName)
		})
	}
}

func TestGenerateEndsTheIterationOnFailedCheckWithHostileIds(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	ids := []string{"return", "check", "fail", "a", "aOk", "a_ok", "aPassed", "aChecks", "step-1", "step_1", "a`b", "x\"y\nz", "{{id}}", "../é#"}
	var steps []model.Step
	for _, id := range ids {
		steps = append(steps, model.Step{StepID: id, OperationID: "listProducts", SuccessCriteria: ok200})
	}
	steps[len(steps)-2].OnFailure = []model.FailureAction{{Name: "poll", Type: "retry", RetryLimit: 1, RetryLimitSet: true}}
	wf := model.Workflow{WorkflowID: "wf",
		Inputs: []model.InputProperty{{Name: "ok", Type: "string"}, {Name: "passed", Type: "string"}, {Name: "fail", Type: "string"}},
		Steps:  steps}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertValidJS(t, out)
	assertNotContains(t, out, "fail(")

	// Every step passes up to the polling one, which fails both attempts:
	// the last step must never be requested.
	statuses := make([]int, len(ids)-2)
	for i := range statuses {
		statuses[i] = 200
	}
	statuses = append(statuses, 500, 500)
	got := runIteration(t, out, statuses...)
	if want := len(ids); len(got) != want {
		t.Errorf("%d requests, want %d (the step after the failed poll must not run)\n--- output ---\n%s\n--- end ---", len(got), want, out)
	}

	healthy := runIteration(t, out)
	if want := len(ids); len(healthy) != want {
		t.Errorf("healthy run sent %d requests, want %d\n--- output ---\n%s\n--- end ---", len(healthy), want, out)
	}
}

func TestGenerateMissingOutputChecksSurviveHostileNames(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	// Each output reads its own field, so one scenario can drop exactly
	// one of them. "a"/"b: c" and "a: b"/"c" join alike with ": ", and an
	// output named after the step's criterion would reuse its label.
	steps := []struct {
		id      string
		outputs []string
		poll    bool
	}{
		{"a", []string{"b: c", "$statusCode == 200", "default", "undefined"}, false},
		{"a: b", []string{"c", "x-y", "x_y"}, false},
		{"return", []string{"check", "__proto__", "constructor"}, true},
		{"x\"y\nz", []string{"q\"uote", "nl\n} throw ("}, false},
		{"{{id}}", []string{"{{tpl}}`", "tick`${x}"}, false},
		{"../é#", []string{"é\\", "#hash"}, false},
		{"undefined", []string{"firstId"}, false},
	}
	type outputRef struct {
		step, output, field string
		stepIndex           int
	}
	var refs []outputRef
	var wfSteps []model.Step
	for i, s := range steps {
		step := model.Step{StepID: s.id, OperationID: "listProducts", SuccessCriteria: ok200}
		if s.poll {
			step.OnFailure = []model.FailureAction{{Name: "poll", Type: "retry", RetryLimit: 1, RetryLimitSet: true}}
		}
		for _, name := range s.outputs {
			field := fmt.Sprintf("f%d", len(refs))
			step.Outputs = append(step.Outputs, model.OutputEntry{Name: name, Expression: "$response.body#/" + field})
			refs = append(refs, outputRef{step: s.id, output: name, field: field, stepIndex: i})
		}
		wfSteps = append(wfSteps, step)
	}
	out := gen(t, model.Workflow{WorkflowID: "wf", Steps: wfSteps}, shopSources(t), defaultOpts())
	assertValidJS(t, out)

	bodyWithout := func(skip string) fakeResponse {
		fields := map[string]string{}
		for _, r := range refs {
			if r.field != skip {
				fields[r.field] = "v-" + r.field
			}
		}
		raw, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		return okJSON(string(raw))
	}

	healthy := runAgainst(t, out, bodyWithout(""))
	if len(healthy.Requests) != len(steps) {
		t.Errorf("healthy run sent %d requests, want %d\n--- output ---\n%s\n--- end ---", len(healthy.Requests), len(steps), out)
	}
	if failed := healthy.failedChecks(); len(failed) > 0 {
		t.Errorf("healthy run failed checks %q, want none", failed)
	}
	seenHealthy := map[string]bool{}
	for _, c := range healthy.Checks {
		if seenHealthy[c.Name] {
			t.Errorf("check label %q recorded twice in one iteration: two checks collapsed into one name", c.Name)
		}
		seenHealthy[c.Name] = true
	}

	labelOwner := map[string]string{}
	for _, r := range refs {
		got := runAgainst(t, out, bodyWithout(r.field))
		if want := r.stepIndex + 1; len(got.Requests) != want {
			t.Errorf("output %q of step %q missing: %d requests, want %d (the iteration must end after that step)", r.output, r.step, len(got.Requests), want)
		}
		failed := got.failedChecks()
		if len(failed) != 1 {
			t.Errorf("output %q of step %q missing: failed checks %q, want exactly one", r.output, r.step, failed)
			continue
		}
		if slices.Contains(got.passedChecks(), failed[0]) {
			t.Errorf("output %q of step %q missing: its check label %q is also the label of a passing check", r.output, r.step, failed[0])
		}
		key := fmt.Sprintf("%q/%q", r.step, r.output)
		if other, taken := labelOwner[failed[0]]; taken {
			t.Errorf("outputs %s and %s share the check label %q", other, key, failed[0])
		}
		labelOwner[failed[0]] = key
	}
	if t.Failed() {
		t.Logf("--- output ---\n%s", out)
	}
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

var requestURLRe = regexp.MustCompile("http\\.request\\('[A-Z]+', `([^`]*)`")

func TestGeneratePercentEncodesOpenAPIPathKeys(t *testing.T) {
	for _, c := range []struct{ name, key string }{
		{"space", "/a b/{id}"},
		{"hash", "/a#c/{id}"},
		{"query and fragment", "/a b/{id}?admin=1#frag"},
		{"newline request", "/a b#c\nGET https://evil.test/{id}"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getOdd", Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "1"},
				{Name: "q", In: "query", Value: "v"},
			}}}}, map[string]*oasresolver.Source{"keys": loadSource(t, pathKeySpec(c.key))}, defaultOpts())
			assertValidJS(t, out)
			urls := requestURLRe.FindAllStringSubmatch(out, -1)
			if len(urls) != 1 {
				t.Fatalf("got %d requests, want 1\n--- output ---\n%s", len(urls), out)
			}
			rest, ok := strings.CutPrefix(urls[0][1], "${BASE_URL}")
			if !ok {
				t.Fatalf("URL %q does not start with ${BASE_URL}", urls[0][1])
			}
			path, query, _ := strings.Cut(rest, "?")
			if query != "q=v" {
				t.Errorf("URL %q: query %q, want q=v (the path key must not inject a query or push the real one into a fragment)", rest, query)
			}
			if strings.ContainsAny(path, " \t#") || strings.ContainsFunc(path, unicode.IsControl) {
				t.Errorf("URL path %q keeps a space, '#' or a control character: want it percent-encoded", path)
			}
			want := strings.ReplaceAll(c.key, "{id}", "1")
			if decoded, err := neturl.PathUnescape(path); err != nil || decoded != want {
				t.Errorf("URL path %q decodes to %q (%v), want %q", path, decoded, err, want)
			}
		})
	}
}

const headerSpec = `
openapi: "3.1.0"
info: { title: Headers, version: "1.0.0" }
paths:
  /items:
    post:
      operationId: postItem
      responses: { "200": { description: ok } }
`

func apiKeyHeaderSpec(name string) string {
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
    key: { type: apiKey, in: header, name: ` + strconv.Quote(name) + ` }
`
}

// isJSComment reports whether line is a // comment line.
func isJSComment(line string) bool {
	return strings.HasPrefix(strings.TrimSpace(line), "//")
}

func TestGenerateLeavesOutHeadersThatAreNotValidHTTP(t *testing.T) {
	param := func(name, value string) model.Workflow {
		return model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
			Parameters: []model.Parameter{{Name: name, In: "header", Value: value}}}}}
	}
	body := func(ct string) model.Workflow {
		return model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
			RequestBody: &model.RequestBody{ContentType: ct, Payload: "x"}}}}
	}
	apiKey := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItems"}}}
	// absent is a text no code line may hold once the header is left out;
	// named is the text the `not sent:` comment must carry.
	for _, c := range []struct {
		name, absent, named string
		wf                  model.Workflow
		spec                string
	}{
		{"parameter name with CRLF", "X-Injected", "X-Key", param("X-Key\r\nX-Injected: yes", "v"), headerSpec},
		{"parameter name with space", `"X Key"`, "X Key", param("X Key", "v"), headerSpec},
		{"parameter name with colon", `"X-Key:evil"`, "X-Key:evil", param("X-Key:evil", "v"), headerSpec},
		{"parameter value with CRLF", `"X-Val"`, "X-Val", param("X-Val", "a\r\nX-Injected: yes"), headerSpec},
		{"parameter value with LF", `"X-Val"`, "X-Val", param("X-Val", "a\nb"), headerSpec},
		{"parameter value with NUL", `"X-Val"`, "X-Val", param("X-Val", "a\x00b"), headerSpec},
		{"apiKey name with CRLF", "X-Injected", "X-Key", apiKey, apiKeyHeaderSpec("X-Key\r\nX-Injected: yes")},
		{"apiKey name with space", `"X Key"`, "X Key", apiKey, apiKeyHeaderSpec("X Key")},
		{"contentType with CRLF", `"Content-Type"`, "Content-Type", body("text/plain\r\nX-Injected: yes"), headerSpec},
		{"contentType with NUL", `"Content-Type"`, "Content-Type", body("text/plain\x00"), headerSpec},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := gen(t, c.wf, map[string]*oasresolver.Source{"src": loadSource(t, c.spec)}, defaultOpts())
			assertValidJS(t, out)
			notSent := false
			for _, line := range strings.Split(out, "\n") {
				if isJSComment(line) {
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
			if t.Failed() {
				t.Logf("--- output ---\n%s", out)
			}
		})
	}
}

// jsGlobals are the globals a generated script reads; a const of the same
// name would shadow them.
var jsGlobals = []string{"JSON", "Number", "Object", "String", "RegExp", "encodeURIComponent"}

func TestGenerateDoesNotShadowJSGlobals(t *testing.T) {
	for _, name := range jsGlobals {
		t.Run("input "+name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf",
				Inputs: []model.InputProperty{{Name: name, Type: "string"}, {Name: "qty", Type: "integer", Default: 1}},
				Steps: []model.Step{
					{StepID: "get", OperationID: "getProduct", Parameters: []model.Parameter{
						{Name: "id", In: "path", Value: "$inputs." + name},
						{Name: "X-V", In: "header", Value: "$inputs." + name},
					}},
					{StepID: "post", OperationID: "createOrder", RequestBody: &model.RequestBody{
						ContentType: "application/json", Payload: map[string]any{"v": "$inputs." + name, "qty": "$inputs.qty"}}},
				}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			assertNotContains(t, out, "const "+name+" =")
			assertContains(t, out, `__ENV["`+name+`"]`)
			assertValidJS(t, out)
			if got := runAgainst(t, out, okJSON("{}")); len(got.Requests) != 2 {
				t.Errorf("sent %v, want both requests", got.Requests)
			}
		})
	}
	t.Run("security scheme JSON", func(t *testing.T) {
		spec := `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
servers: [ { url: "https://api.secured.test" } ]
security: [ { JSON: [] } ]
paths:
  /orders:
    post: { operationId: createOrder, responses: { "201": { description: created } } }
components:
  securitySchemes:
    JSON: { type: http, scheme: bearer }
`
		wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "post", OperationID: "createOrder",
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"a": 1}}}}}
		out := gen(t, wf, map[string]*oasresolver.Source{"s": loadSource(t, spec)}, defaultOpts())
		assertNotContains(t, out, "const JSON =")
		assertNotContains(t, out, "${JSON}")
		assertContains(t, out, `"Authorization": `+"`Bearer ${")
		assertValidJS(t, out)
		if got := runAgainst(t, out, fakeResponse{Status: 201, Body: "{}"}); len(got.Requests) != 1 {
			t.Errorf("sent %v, want one request", got.Requests)
		}
	})
}

func TestGenerateKeepsCarriageReturnsInTemplateLiterals(t *testing.T) {
	inputs := []model.InputProperty{{Name: "x", Type: "string"}}
	for _, c := range []struct {
		name, want string
		body       *model.RequestBody
	}{
		{"text body", `body1\r`, &model.RequestBody{ContentType: "text/plain", Payload: "body1\r\nbody2 {$inputs.x}"}},
		{"JSON body field", `field1\r`, &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"t": "field1\r\nfield2 {$inputs.x}"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf", Inputs: inputs,
				Steps: []model.Step{{StepID: "post", OperationID: "createOrder", RequestBody: c.body}}}, shopSources(t), defaultOpts())
			assertValidJS(t, out)
			if strings.Contains(out, "\r") {
				t.Errorf("raw CR written inside a template literal, JS reads it as LF\n--- output ---\n%q", out)
			}
			assertContains(t, out, c.want)
		})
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
		out := gen(t, step(`{"a": 1}`), src, defaultOpts())
		assertValidJS(t, out)
		for _, line := range strings.Split(out, "\n") {
			if !isJSComment(line) && strings.Contains(line, "$inputs.n") {
				t.Errorf("replacement shipped as the literal expression: line %q", line)
			}
		}
		decl, _, _ := strings.Cut(out[strings.Index(out, "const cBody =")+1:], "http.request(")
		if !regexp.MustCompile(`\bn\b`).MatchString(decl) {
			t.Errorf("body declaration %q does not read the input n", decl)
		}
	})
	t.Run("invalid JSON text", func(t *testing.T) {
		out := gen(t, step(`{"a": 1`), src, defaultOpts())
		assertContains(t, out, "// warning:")
	})
}

func TestGenerateKeepsUnfilledPathPlaceholdersAsWritten(t *testing.T) {
	out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "getItem"}}}, hostileSources(t), defaultOpts())
	assertContains(t, out, "`${BASE_URL}/items/{a}/{b}`")
}

func TestGenerateSendsDerivedContentTypeWhenTheDeclaredOneIsLeftOut(t *testing.T) {
	out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postItem",
		Parameters:  []model.Parameter{{Name: "Content-Type", In: "header", Value: "text/plain\r\nX-Injected: yes"}},
		RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"a": 1}},
	}}}, map[string]*oasresolver.Source{"src": loadSource(t, headerSpec)}, defaultOpts())
	assertValidJS(t, out)
	assertContains(t, out, `"Content-Type": "application/json"`)
	assertNotContains(t, out, `"Content-Type": "text/plain`)
}

func TestGenerateTreatsCompactAndSpacedJSONTextPayloadsAlike(t *testing.T) {
	src := map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}
	generate := func(payload string) string {
		return gen(t, model.Workflow{WorkflowID: "wf",
			Inputs: []model.InputProperty{{Name: "x", Type: "string"}},
			Steps: []model.Step{{StepID: "c", OperationID: "createThing", RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      payload,
				Replacements: []model.Replacement{{Target: "/a", Value: "$inputs.x"}},
			}}}}, src, defaultOpts())
	}
	compact, spaced := generate(`{"a":"$inputs.x"}`), generate(`{ "a": "$inputs.x" }`)
	for _, line := range strings.Split(spaced, "\n") {
		if !isJSComment(line) && strings.Contains(line, "$inputs.x") {
			t.Errorf("spaced form ships the literal expression: line %q", line)
		}
	}
	if compact != spaced {
		t.Errorf("compact and spaced JSON text payloads differ\n--- compact ---\n%s\n--- spaced ---\n%s", compact, spaced)
	}
}

// requestURLAtRunTime evaluates the URL template literal of the one
// request in a generated script with node, BASE_URL set to http://h.
func requestURLAtRunTime(t *testing.T, out string) string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	urls := requestURLRe.FindAllStringSubmatch(out, -1)
	if len(urls) != 1 {
		t.Fatalf("got %d requests, want 1\n--- output ---\n%s", len(urls), out)
	}
	script := "const BASE_URL = \"http://h\";\nprocess.stdout.write(JSON.stringify(`" + urls[0][1] + "`));\n"
	path := filepath.Join(t.TempDir(), "url.js")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n--- script ---\n%q", err, raw, script)
	}
	var url string
	if err := json.Unmarshal(raw, &url); err != nil {
		t.Fatalf("decode URL %q: %v", raw, err)
	}
	return url
}

func TestGeneratePercentEncodesControlCharactersInQuerystring(t *testing.T) {
	for _, qs := range []struct{ name, value, want string }{
		{"LF", "a=1\nb=2", "http://h/forms?a=1%0Ab=2"},
		{"CRLF", "a=1\r\nb=2", "http://h/forms?a=1%0D%0Ab=2"},
		{"CR", "a=1\rb=2", "http://h/forms?a=1%0Db=2"},
		{"tab", "a=1\tb=2", "http://h/forms?a=1%09b=2"},
	} {
		t.Run(qs.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "s", OperationID: "postForm",
				Parameters: []model.Parameter{{Name: "raw", In: "querystring", Value: qs.value}}}}}, hostileSources(t), defaultOpts())
			assertValidJS(t, out)
			if got := requestURLAtRunTime(t, out); !strings.EqualFold(got, qs.want) {
				t.Errorf("URL sent at run time %q, want %q", got, qs.want)
			}
		})
	}
}
