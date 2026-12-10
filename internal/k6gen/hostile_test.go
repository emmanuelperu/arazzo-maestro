package k6gen

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
