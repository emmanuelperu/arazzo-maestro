package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/hurlgen"
	"github.com/emmanuelperu/arazzo-maestro/internal/k6gen"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

var hurlRequestLine = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS|TRACE|CONNECT) `)

// requestedSteps lists, in file order, the step of every request: the id
// of the closest step marker above it ("" when the request has none).
func requestedSteps(out, marker string, isRequest func(string) bool) []string {
	var steps []string
	current := ""
	for line := range strings.SplitSeq(out, "\n") {
		if id, ok := strings.CutPrefix(strings.TrimSpace(line), marker); ok {
			current = id
			continue
		}
		if isRequest(line) {
			steps = append(steps, current)
			current = ""
		}
	}
	return steps
}

func hurlRequestedSteps(out string) []string {
	return requestedSteps(out, "# Step: ", hurlRequestLine.MatchString)
}

func k6RequestedSteps(out string) []string {
	return requestedSteps(out, "// Step: ", func(line string) bool {
		return !strings.HasPrefix(strings.TrimSpace(line), "//") && strings.Contains(line, "http.request(")
	})
}

// notGeneratedLines returns the header lines naming a step that produces
// no request, stripped of the comment prefix.
func notGeneratedLines(out, prefix string) []string {
	var lines []string
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(line, prefix+"not generated: step "); ok {
			lines = append(lines, rest)
		}
	}
	return lines
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestGenFollowsTheCheckoutBranchingSuccessPath(t *testing.T) {
	out := t.TempDir()
	arazzo := filepath.Join(examplesDir(t), "checkout-branching.arazzo.yaml")
	for _, kind := range []string{"e2e", "perf"} {
		if stdout, _, err := runCmd(t, "test", "gen", kind, arazzo, "-o", out); err != nil {
			t.Fatalf("test gen %s: %v\n%s", kind, err, stdout)
		}
	}
	cases := []struct {
		name, path, prefix string
		requested          func(string) []string
	}{
		{"hurl", filepath.Join(out, "e2e", "hurl", "checkout-branching", "checkout-with-branching.hurl"), "# ", hurlRequestedSteps},
		{"k6", filepath.Join(out, "perf", "k6", "checkout-branching", "checkout-with-branching.k6.js"), "// ", k6RequestedSteps},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := readFile(t, c.path)
			if steps := c.requested(got); !slices.Equal(steps, []string{"pay", "confirm-order"}) {
				t.Errorf("requests for steps %q, want [pay confirm-order]\n%s", steps, got)
			}
			if want := "\n" + c.prefix + "not generated: step cancel-order is only reachable through onFailure/goto\n"; !strings.Contains(got, want) {
				t.Errorf("header missing %q\n%s", want, got)
			}
			if strings.Contains(got, "\n"+c.prefix+"warning") {
				t.Errorf("a header warning remains although every branch is followed\n%s", got)
			}
		})
	}
}

func TestGenMatchesTheCommittedOutputOfEveryExample(t *testing.T) {
	out := t.TempDir()
	golden := filepath.Join(examplesDir(t), "generated")
	examples, err := filepath.Glob(filepath.Join(examplesDir(t), "*.arazzo.yaml"))
	if err != nil || len(examples) == 0 {
		t.Fatalf("no example found: %v", err)
	}
	for _, arazzo := range examples {
		example := arazzoBaseName(arazzo)
		lintOut, _, _ := runCmd(t, "lint", arazzo)
		lintClean := strings.Contains(lintOut, "no issues found")
		for _, k := range []struct{ kind, dir string }{
			{"e2e", filepath.Join("e2e", "hurl", example)},
			{"perf", filepath.Join("perf", "k6", example)},
		} {
			stdout, stderr, err := runCmd(t, "test", "gen", k.kind, arazzo, "-o", out)
			if err != nil {
				t.Fatalf("test gen %s %s: %v\n%s", k.kind, example, err, stdout)
			}
			if example == "order-events" {
				stderr = strings.TrimPrefix(stderr, asyncAPIWarning)
			}
			if lintClean && stderr != "" {
				t.Errorf("test gen %s %s: a document with no finding must keep stderr empty, got %q", k.kind, example, stderr)
			}
			want, err := os.ReadDir(filepath.Join(golden, k.dir))
			if err != nil {
				t.Fatal(err)
			}
			var wantStdout []string
			for _, f := range want {
				rel := filepath.Join(k.dir, f.Name())
				wantStdout = append(wantStdout, "wrote "+filepath.Join(out, rel))
				if got, wantBody := readFile(t, filepath.Join(out, rel)), readFile(t, filepath.Join(golden, rel)); got != wantBody {
					t.Errorf("%s differs from examples/generated\n--- got ---\n%s", rel, got)
				}
			}
			gotStdout := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
			slices.Sort(gotStdout)
			if !slices.Equal(gotStdout, wantStdout) {
				t.Errorf("test gen %s %s: stdout = %q, want one 'wrote' line per file %q", k.kind, example, gotStdout, wantStdout)
			}
		}
	}
}

func TestHurlAndK6FollowTheSamePath(t *testing.T) {
	const spec = `
openapi: "3.1.0"
info: { title: Ping, version: "1.0.0" }
paths:
  /ping:
    get:
      operationId: ping
      responses: { "200": { description: ok } }
`
	specPath := filepath.Join(t.TempDir(), "ping.yaml")
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := oasresolver.Load(specPath)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]*oasresolver.Source{"api": src}

	step := func(id string, onSuccess ...model.SuccessAction) model.Step {
		return model.Step{StepID: id, OperationID: "ping", OnSuccess: onSuccess}
	}
	to := func(id string) model.SuccessAction {
		return model.SuccessAction{Name: "to-" + id, Type: "goto", StepID: id}
	}
	end := model.SuccessAction{Name: "done", Type: "end"}
	conditional := func(a model.SuccessAction) model.SuccessAction {
		a.Criteria = []model.SuccessCriterion{{Condition: "$statusCode == 201"}}
		return a
	}
	withFailureGoto := step("pay", to("confirm"))
	withFailureGoto.OnFailure = []model.FailureAction{{Name: "declined", Type: "goto", StepID: "cancel"}}

	cases := []struct {
		name     string
		steps    []model.Step
		wantPath []string
	}{
		{"failure branch", []model.Step{withFailureGoto, step("confirm", end), step("cancel", end)}, []string{"pay", "confirm"}},
		{"goto forward", []model.Step{step("a", to("c")), step("b"), step("c")}, []string{"a", "c"}},
		{"goto backward", []model.Step{step("a", to("c")), step("b", end), step("c", to("b"))}, []string{"a", "c", "b"}},
		{"end mid-workflow", []model.Step{step("a"), step("b", end), step("c")}, []string{"a", "b"}},
		{"loop", []model.Step{step("a"), step("b", to("a")), step("c")}, []string{"a", "b"}},
		{"first unconditional action", []model.Step{step("a", conditional(to("b")), to("c")), step("b"), step("c")}, []string{"a", "c"}},
		{"only conditional actions", []model.Step{step("a", conditional(to("c"))), step("b", to("d")), step("c"), step("d")}, []string{"a", "b", "d"}},
		{"goto workflow", []model.Step{step("a", model.SuccessAction{Name: "handoff", Type: "goto", WorkflowID: "other"}), step("b")}, []string{"a"}},
		{"conditional end before goto", []model.Step{step("a", conditional(end), to("c")), step("b"), step("c")}, []string{"a", "c"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: c.steps}
			hurl, err := hurlgen.Generate(wf, sources)
			if err != nil {
				t.Fatal(err)
			}
			k6, err := k6gen.Generate(wf, sources, k6gen.Options{VUs: 1, Duration: "1s"})
			if err != nil {
				t.Fatal(err)
			}
			hurlPath, k6Path := hurlRequestedSteps(hurl), k6RequestedSteps(k6)
			if !slices.Equal(hurlPath, c.wantPath) || !slices.Equal(k6Path, c.wantPath) {
				t.Errorf("requests: hurl %q, k6 %q, want %q", hurlPath, k6Path, c.wantPath)
			}
			hurlSkipped, k6Skipped := notGeneratedLines(hurl, "# "), notGeneratedLines(k6, "// ")
			if !slices.Equal(hurlSkipped, k6Skipped) {
				t.Errorf("not generated: hurl %q, k6 %q", hurlSkipped, k6Skipped)
			}
			if want := len(c.steps) - len(c.wantPath); len(hurlSkipped) != want {
				t.Errorf("hurl names %d not-generated steps %q, want %d", len(hurlSkipped), hurlSkipped, want)
			}
		})
	}
}
