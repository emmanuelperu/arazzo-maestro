package k6gen

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

var k6ImportLine = regexp.MustCompile(`(?m)^import .* from 'k6(/http)?';\n`)

// runIteration runs the default function of a generated script once in
// node, with k6 stubbed: http.request answers the n-th call with
// statuses[n] (200 past the end) and check() follows k6, evaluating every
// predicate and returning false when any fails. It returns "METHOD path"
// for every request the iteration sent.
func runIteration(t *testing.T, script string, statuses ...int) []string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	codes := make([]string, len(statuses))
	for i, s := range statuses {
		codes[i] = strconv.Itoa(s)
	}
	stub := `const __ENV = {};
const __requests = [];
const __statuses = [` + strings.Join(codes, ", ") + `];
const http = {
  request(method, url) {
    const status = __statuses[__requests.length] ?? 200;
    __requests.push(method + " " + new URL(url).pathname);
    const body = JSON.stringify({ items: [{ id: "p1" }], id: "o1" });
    return { status, headers: {}, body, json(p) {
      const v = JSON.parse(body);
      return p === undefined ? v : p.split(".").reduce((o, k) => (o == null ? undefined : o[k]), v);
    } };
  },
};
function check(res, checks) {
  let ok = true;
  for (const f of Object.values(checks)) { if (!f(res)) ok = false; }
  return ok;
}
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
	out, err := exec.Command(node, path).Output()
	if err != nil {
		t.Fatalf("node: %v\n--- script ---\n%s", err, full)
	}
	var requests []string
	if err := json.Unmarshal(out, &requests); err != nil {
		t.Fatalf("decode requests %q: %v", out, err)
	}
	return requests
}

var returnStatement = regexp.MustCompile(`\breturn\b`)

// stepReturns reports whether the code generated for stepID, from its
// `// Step:` marker to the next one or the end of the default function,
// holds a return statement.
func stepReturns(t *testing.T, out, stepID string) bool {
	t.Helper()
	_, body, ok := strings.Cut(out, "export default function () {\n")
	if !ok {
		t.Fatalf("no default function\n%s", out)
	}
	_, segment, ok := strings.Cut(body, "  // Step: "+stepID+"\n")
	if !ok {
		t.Fatalf("no step %q in the default function\n%s", stepID, out)
	}
	if i := strings.Index(segment, "  // Step: "); i >= 0 {
		segment = segment[:i]
	}
	for line := range strings.SplitSeq(segment, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") {
			continue
		}
		if returnStatement.MatchString(trimmed) {
			return true
		}
	}
	return false
}

func TestGenerateDefaultsChecksThresholdToAllPassing(t *testing.T) {
	tests := []struct {
		name       string
		thresholds map[string][]string
		want       []string
	}{
		{name: "no thresholds", thresholds: nil,
			want: []string{"  thresholds: {\n    \"checks\": [\"rate==1\"],\n  },\n"}},
		{name: "empty thresholds", thresholds: map[string][]string{},
			want: []string{"  thresholds: {\n    \"checks\": [\"rate==1\"],\n  },\n"}},
		{name: "other metrics kept alongside",
			thresholds: map[string][]string{
				"http_req_duration": {"p(95)<500"},
				"http_req_failed":   {"rate<0.01"},
			},
			want: []string{
				`    "checks": ["rate==1"],` + "\n",
				`    "http_req_duration": ["p(95)<500"],` + "\n",
				`    "http_req_failed": ["rate<0.01"],` + "\n",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf"}, nil, Options{VUs: 1, Duration: "30s", Thresholds: tt.thresholds})
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			if n := strings.Count(out, `"checks"`); n != 1 {
				t.Errorf("checks threshold emitted %d times, want 1\n%s", n, out)
			}
			assertValidJS(t, out)
		})
	}
}

func TestGenerateCallerChecksThresholdReplacesDefault(t *testing.T) {
	tests := []struct {
		name  string
		exprs []string
		want  string
	}{
		{name: "one expression", exprs: []string{"rate>0.9"}, want: `    "checks": ["rate>0.9"],` + "\n"},
		{name: "several expressions", exprs: []string{"rate>0.9", "rate>0.5"}, want: `    "checks": ["rate>0.9", "rate>0.5"],` + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, model.Workflow{WorkflowID: "wf"}, nil, Options{VUs: 1, Duration: "30s",
				Thresholds: map[string][]string{"checks": tt.exprs, "http_req_duration": {"p(95)<500"}}})
			assertContains(t, out, tt.want)
			assertContains(t, out, `    "http_req_duration": ["p(95)<500"],`)
			assertNotContains(t, out, "rate==1")
		})
	}
}

// chainWorkflow lists products, fetches the first one with the captured
// id, then creates an order: three requests on three distinct paths.
func chainWorkflow(first model.Step) model.Workflow {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	return model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		first,
		{StepID: "get", OperationID: "getProduct", SuccessCriteria: ok200,
			Parameters: []model.Parameter{{Name: "id", In: "path", Value: "$steps.list.outputs.firstId"}}},
		{StepID: "create", OperationID: "createOrder", SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 201"}}},
	}}
}

func listStep(crits []model.SuccessCriterion, onFailure ...model.FailureAction) model.Step {
	return model.Step{StepID: "list", OperationID: "listProducts", SuccessCriteria: crits, OnFailure: onFailure,
		Outputs: []model.OutputEntry{{Name: "firstId", Expression: "$response.body#/items/0/id"}}}
}

func TestGenerateEndsTheIterationOnFailedCheck(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	poll := model.FailureAction{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}
	tests := []struct {
		name     string
		first    model.Step
		statuses []int
		want     []string
	}{
		{name: "plain step fails", first: listStep(ok200), statuses: []int{500},
			want: []string{"GET /products"}},
		{name: "plain step with an unchecked criterion beside a checked one fails",
			first:    listStep([]model.SuccessCriterion{{Condition: "$statusCode == 200"}, {Condition: "$statusCode == 200 || $statusCode == 201"}}),
			statuses: []int{500},
			want:     []string{"GET /products"}},
		{name: "middle step fails", first: listStep(ok200), statuses: []int{200, 500},
			want: []string{"GET /products", "GET /products/p1"}},
		{name: "polling step exhausts its retries", first: listStep(ok200, poll), statuses: []int{500, 500, 500},
			want: []string{"GET /products", "GET /products", "GET /products"}},
		{name: "polling step recovers", first: listStep(ok200, poll), statuses: []int{500, 200},
			want: []string{"GET /products", "GET /products", "GET /products/p1", "POST /orders"}},
		{name: "every step passes", first: listStep(ok200), statuses: nil,
			want: []string{"GET /products", "GET /products/p1", "POST /orders"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, chainWorkflow(tt.first), shopSources(t), defaultOpts())
			assertValidJS(t, out)
			assertNotContains(t, out, "fail(")
			if !stepReturns(t, out, "list") {
				t.Errorf("step list has a checked criterion but no return before the next step\n%s", out)
			}
			if got := runIteration(t, out, tt.statuses...); !slices.Equal(got, tt.want) {
				t.Errorf("requests %q, want %q\n--- output ---\n%s\n--- end ---", got, tt.want, out)
			}
		})
	}
}

func TestGenerateKeepsGoingAfterAStepWithNoCheckedCriterion(t *testing.T) {
	tests := []struct {
		name  string
		first model.Step
	}{
		{name: "no success criteria", first: listStep(nil)},
		{name: "only untranslatable criteria", first: listStep([]model.SuccessCriterion{{Condition: "$statusCode == 200 || $statusCode == 201"}})},
		{name: "retry with nothing checked", first: listStep(
			[]model.SuccessCriterion{{Condition: "$statusCode == 200 || $statusCode == 201"}},
			model.FailureAction{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := gen(t, chainWorkflow(tt.first), shopSources(t), defaultOpts())
			assertValidJS(t, out)
			if stepReturns(t, out, "list") {
				t.Errorf("step list checks nothing but emits a return\n%s", out)
			}
			want := []string{"GET /products", "GET /products/p1", "POST /orders"}
			if got := runIteration(t, out, 500); !slices.Equal(got, want) {
				t.Errorf("requests %q, want %q\n--- output ---\n%s\n--- end ---", got, want, out)
			}
		})
	}
}
