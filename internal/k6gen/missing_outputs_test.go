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

type fakeResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type recordedCheck struct {
	Name string `json:"name"`
	Pass bool   `json:"pass"`
}

type iterationResult struct {
	Requests []string        `json:"requests"`
	Checks   []recordedCheck `json:"checks"`
}

func (r iterationResult) failedChecks() []string {
	var names []string
	for _, c := range r.Checks {
		if !c.Pass {
			names = append(names, c.Name)
		}
	}
	return names
}

func (r iterationResult) passedChecks() []string {
	var names []string
	for _, c := range r.Checks {
		if c.Pass {
			names = append(names, c.Name)
		}
	}
	return names
}

// runAgainst runs the default function of a generated script once in
// node, with k6 stubbed: the n-th request gets responses[n] (the last one
// past the end), json(path) follows k6 (undefined for a missing path,
// null for a JSON null) and check() records every entry it evaluates,
// function or plain value, as k6 does. It returns "METHOD path" for every
// request sent and every check recorded, in order.
func runAgainst(t *testing.T, script string, responses ...fakeResponse) iterationResult {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	if len(responses) == 0 {
		t.Fatal("runAgainst needs at least one response")
	}
	for i := range responses {
		if responses[i].Headers == nil {
			responses[i].Headers = map[string]string{}
		}
	}
	raw, err := json.Marshal(responses)
	if err != nil {
		t.Fatal(err)
	}
	stub := `const __ENV = {};
const __requests = [];
const __checks = [];
const __responses = ` + string(raw) + `;
const http = {
  request(method, url) {
    const spec = __responses[Math.min(__requests.length, __responses.length - 1)];
    __requests.push(method + " " + new URL(url).pathname);
    return { status: spec.status, headers: { ...spec.headers }, body: spec.body, json(p) {
      const v = JSON.parse(spec.body);
      if (p === undefined) return v;
      let o = v;
      for (const k of p.split(".")) {
        if (o === null || typeof o !== "object" || !Object.prototype.hasOwnProperty.call(o, k)) return undefined;
        o = o[k];
      }
      return o;
    } };
  },
};
function check(val, sets) {
  let ok = true;
  for (const [name, f] of Object.entries(sets)) {
    const pass = Boolean(typeof f === "function" ? f(val) : f);
    __checks.push({ name, pass });
    if (!pass) ok = false;
  }
  return ok;
}
function sleep() {}
`
	body := k6ImportLine.ReplaceAllString(script, "")
	body = strings.Replace(body, "export const options", "const options", 1)
	body = strings.Replace(body, "export default function ()", "function __iteration()", 1)
	full := stub + body + "\n__iteration();\nprocess.stdout.write(JSON.stringify({ requests: __requests, checks: __checks }));\n"
	path := filepath.Join(t.TempDir(), "iteration.mjs")
	if err := os.WriteFile(path, []byte(full), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, path).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n--- script ---\n%s", err, out, full)
	}
	var res iterationResult
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("decode iteration %q: %v", out, err)
	}
	return res
}

func okJSON(body string) fakeResponse {
	return fakeResponse{Status: 200, Body: body}
}

// createdOrder answers chainWorkflow's last step, which expects a 201.
var createdOrder = fakeResponse{Status: 201, Body: `{"id":"o1"}`}

// missingOutputCases are steps whose success criteria (if any) pass while
// the output firstId, read by the next step's path, is absent from the
// response.
func missingOutputCases() []struct {
	name     string
	first    model.Step
	response fakeResponse
} {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	poll := model.FailureAction{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}
	noID := okJSON(`{"items":[{"name":"no id here"}]}`)
	headerStep := model.Step{StepID: "list", OperationID: "listProducts", SuccessCriteria: ok200,
		Outputs: []model.OutputEntry{{Name: "firstId", Expression: "$response.header.X-First-Id"}}}
	return []struct {
		name     string
		first    model.Step
		response fakeResponse
	}{
		{"plain step, body pointer missing", listStep(ok200), noID},
		{"plain step, empty items", listStep(ok200), okJSON(`{"items":[]}`)},
		{"polling step, body pointer missing", listStep(ok200, poll), noID},
		{"step with no success criteria", listStep(nil), noID},
		{"step with only untranslatable criteria", listStep([]model.SuccessCriterion{{Condition: "$statusCode == 200 || $statusCode == 201"}}), noID},
		{"header output missing", headerStep, fakeResponse{Status: 200, Headers: map[string]string{"X-Other": "x"}, Body: "{}"}},
	}
}

func TestGenerateEndsTheIterationWhenAStepOutputIsMissing(t *testing.T) {
	for _, tt := range missingOutputCases() {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, chainWorkflow(tt.first), shopSources(t), defaultOpts())
			assertValidJS(t, out)
			got := runAgainst(t, out, tt.response, okJSON(`{"id":"p1"}`), createdOrder)
			if want := []string{"GET /products"}; !slices.Equal(got.Requests, want) {
				t.Errorf("requests %q, want %q (no request may be built from a missing output)\n--- output ---\n%s\n--- end ---", got.Requests, want, out)
			}
		})
	}

	t.Run("output no later step reads", func(t *testing.T) {
		wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
				Outputs:         []model.OutputEntry{{Name: "total", Expression: "$response.body#/total"}}},
			{StepID: "create", OperationID: "createOrder"},
		}}
		out := gen(t, wf, shopSources(t), defaultOpts())
		assertValidJS(t, out)
		got := runAgainst(t, out, okJSON(`{"items":[]}`), createdOrder)
		if want := []string{"GET /products"}; !slices.Equal(got.Requests, want) {
			t.Errorf("requests %q, want %q\n--- output ---\n%s\n--- end ---", got.Requests, want, out)
		}
	})
}

func TestGenerateRecordsAMissingOutputAsAFailedCheck(t *testing.T) {
	for _, tt := range missingOutputCases() {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, chainWorkflow(tt.first), shopSources(t), defaultOpts())
			got := runAgainst(t, out, tt.response, okJSON(`{"id":"p1"}`), createdOrder)
			failed := got.failedChecks()
			if len(failed) != 1 {
				t.Fatalf("failed checks %q, want exactly one for the missing output\n--- output ---\n%s\n--- end ---", failed, out)
			}
			if !strings.Contains(failed[0], "list") || !strings.Contains(failed[0], "firstId") {
				t.Errorf("failed check %q does not name step list and output firstId", failed[0])
			}
			for _, c := range tt.first.SuccessCriteria {
				if _, ok := criterionPredicate(c); ok && !slices.Contains(got.passedChecks(), "list: "+c.Condition) {
					t.Errorf("criterion check %q did not pass, so the failure is not the missing output's; checks %+v", c.Condition, got.Checks)
				}
			}
		})
	}
}

func TestGenerateKeepsGoingWhenAnOutputHoldsAFalsyValue(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	poll := model.FailureAction{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}
	kinds := []struct {
		name  string
		crits []model.SuccessCriterion
		retry []model.FailureAction
	}{
		{"plain step", ok200, nil},
		{"polling step", ok200, []model.FailureAction{poll}},
		{"step with no success criteria", nil, nil},
	}
	values := []struct{ name, json string }{
		{"null", "null"},
		{"zero", "0"},
		{"false", "false"},
		{"empty string", `""`},
	}
	for _, k := range kinds {
		for _, v := range values {
			t.Run(k.name+"/"+v.name, func(t *testing.T) {
				first := listStep(k.crits, k.retry...)
				first.Outputs = append(first.Outputs,
					model.OutputEntry{Name: "tag", Expression: "$response.header.X-Tag"},
					model.OutputEntry{Name: "code", Expression: "$statusCode"},
					model.OutputEntry{Name: "all", Expression: "$response.body"},
				)
				out := gen(t, chainWorkflow(first), shopSources(t), defaultOpts())
				assertValidJS(t, out)
				listed := fakeResponse{Status: 200,
					Headers: map[string]string{"X-Tag": ""},
					Body:    `{"items":[{"id":` + v.json + `}]}`}
				got := runAgainst(t, out, listed, okJSON(`{"id":"p1"}`), createdOrder)
				if len(got.Requests) != 3 || got.Requests[2] != "POST /orders" {
					t.Errorf("requests %q, want all three steps (a falsy output is present)\n--- output ---\n%s\n--- end ---", got.Requests, out)
				}
				if failed := got.failedChecks(); len(failed) > 0 {
					t.Errorf("failed checks %q, want none", failed)
				}
			})
		}
	}
}

func TestGenerateIgnoresUntranslatableOutputs(t *testing.T) {
	unsupported := []model.OutputEntry{
		{Name: "weird", Expression: "$unknown.thing"},
		{Name: "sel", Context: "$response.body", Selector: "$.a", SelectorType: "jsonpath"},
		{Name: "xml", Context: "$response.body", Selector: "/a", SelectorType: "xpath"},
		{Name: "url", Expression: "$url"},
	}
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	poll := model.FailureAction{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}
	tests := []struct {
		name  string
		first model.Step
	}{
		{"plain step", listStep(ok200)},
		{"polling step", listStep(ok200, poll)},
		{"step with no success criteria", listStep(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := tt.first
			first.Outputs = append(first.Outputs, unsupported...)
			out := gen(t, chainWorkflow(first), shopSources(t), defaultOpts())
			assertValidJS(t, out)
			for _, o := range unsupported {
				assertContains(t, out, "const list_"+o.Name+" = null; // unsupported: ")
			}
			got := runAgainst(t, out, okJSON(`{"items":[{"id":"p1"}]}`), okJSON(`{"id":"p1"}`), createdOrder)
			if len(got.Requests) != 3 || got.Requests[2] != "POST /orders" {
				t.Errorf("requests %q, want all three steps (an untranslated output never ends the iteration)\n--- output ---\n%s\n--- end ---", got.Requests, out)
			}
			if failed := got.failedChecks(); len(failed) > 0 {
				t.Errorf("failed checks %q, want none", failed)
			}
			for _, c := range got.Checks {
				for _, o := range unsupported {
					if strings.Contains(c.Name, o.Name) {
						t.Errorf("check %q names untranslated output %q; it must add no check", c.Name, o.Name)
					}
				}
			}
		})
	}
}
