package hurlgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// assertHurlFmtCheckAccepts runs `hurlfmt --check`, which exits 3 on a
// file it would only reformat and 2 on a parse error: only 2 fails.
func assertHurlFmtCheckAccepts(t *testing.T, out string) {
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
	cmd := exec.Command(bin, "--check", path)
	msg, err := cmd.CombinedOutput()
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 2 {
		t.Errorf("hurlfmt --check: parse error %v\n%s\n--- output ---\n%s", err, msg, out)
	}
}

// stepBlock returns the generated text of one step, from its `# Step:`
// marker to the next one.
func stepBlock(t *testing.T, out, stepID string) string {
	t.Helper()
	_, block, ok := strings.Cut(out, "# Step: "+stepID+"\n")
	if !ok {
		t.Fatalf("no step %q in output\n%s", stepID, out)
	}
	if i := strings.Index(block, "# Step: "); i >= 0 {
		block = block[:i]
	}
	return block
}

func TestGenerateCapturesResponseHeaderOutputs(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "postItem", Outputs: []model.OutputEntry{
			{Name: "reqId", Expression: "$response.header.X-Request-Id"},
			{Name: "loc", Expression: "$response.header.Location"},
			{Name: "etag", Expression: "$response.header.ETag"},
			{Name: "lower", Expression: "$response.header.x-rate-limit"},
			{Name: "tchars", Expression: "$response.header.X!#$%&'*+.^_`|~1"},
		}},
	}})
	assertHurlFmtCheckAccepts(t, out)
	assertContains(t, out, "[Captures]\n")
	for _, want := range []string{
		`a_reqId: header "X-Request-Id"` + "\n",
		`a_loc: header "Location"` + "\n",
		`a_etag: header "ETag"` + "\n",
		`a_lower: header "x-rate-limit"` + "\n",
		"a_tchars: header \"X!#$%&'*+.^_`|~1\"\n",
	} {
		assertContains(t, out, want)
	}
	assertNotContains(t, out, "unsupported capture")
}

func TestGenerateChainsResponseHeaderOutputsToLaterSteps(t *testing.T) {
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "postItem", Outputs: []model.OutputEntry{
			{Name: "reqId", Expression: "$response.header.X-Request-Id"},
			{Name: "loc", Expression: "$response.header.Location"},
			{Name: "etag", Expression: "$response.header.ETag"},
		}},
		{StepID: "b", OperationID: "getItem",
			Parameters: []model.Parameter{
				{Name: "id", In: "path", Value: "$steps.a.outputs.reqId"},
				{Name: "sub", In: "path", Value: "v-{$steps.a.outputs.etag}"},
				{Name: "If-Match", In: "header", Value: "$steps.a.outputs.etag"},
				{Name: "X-Trace", In: "header", Value: "req-{$steps.a.outputs.reqId}"},
				{Name: "next", In: "query", Value: "$steps.a.outputs.loc"},
			},
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{
				"ref":  "$steps.a.outputs.reqId",
				"note": "at {$steps.a.outputs.loc}",
			}},
		},
	}})
	assertHurlFmtCheckAccepts(t, out)
	b := stepBlock(t, out, "b")
	for _, want := range []string{
		"GET {{baseUrl}}/items/{{a_reqId}}/v-{{a_etag}}\n",
		"If-Match: {{a_etag}}\n",
		"X-Trace: req-{{a_reqId}}\n",
		"next: {{a_loc}}\n",
		`"ref": "{{a_reqId}}"`,
		`"note": "at {{a_loc}}"`,
	} {
		assertContains(t, b, want)
	}
	assertNotContains(t, b, "$steps.")
	assertNotContains(t, out, "unsupported")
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
		{"newline in name", model.OutputEntry{Name: "o", Expression: "$response.header.X\nGET http://evil"}},
		{"non-ASCII name", model.OutputEntry{Name: "o", Expression: "$response.header.X-Réf"}},
		{"jsonpath selector", model.OutputEntry{Name: "o", Context: "$response.header.Location", Selector: "$.a", SelectorType: "jsonpath"}},
		{"jsonpointer selector", model.OutputEntry{Name: "o", Context: "$response.header.Location", Selector: "/a", SelectorType: "jsonpointer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
				{StepID: "a", OperationID: "postItem", Outputs: []model.OutputEntry{tt.output}},
				{StepID: "b", OperationID: "getItem", Parameters: []model.Parameter{{Name: "X-O", In: "header", Value: "$steps.a.outputs.o"}}},
			}})
			assertHurlFmtCheckAccepts(t, out)
			assertContains(t, out, "# unsupported capture (not translated): o: ")
			assertNotContains(t, out, "[Captures]")
			assertNotContains(t, out, "{{a_o}}")
			assertNotContains(t, out, "\nGET http://evil")
		})
	}
}

func TestGenerateHeaderOutputsSurviveHostileNames(t *testing.T) {
	headerOutputs := []model.OutputEntry{
		{Name: "default", Expression: "$response.header.X-A"},
		{Name: "b_c", Expression: "$response.header.X-B"},
		{Name: "my out", Expression: "$response.header.X-C"},
		{Name: "my_out", Expression: "$response.header.X-D"},
		{Name: "q\"uote", Expression: "$response.header.X-E"},
		{Name: "back`tick#", Expression: "$response.header.X-F"},
		{Name: "{{tpl}}", Expression: "$response.header.X-G"},
		{Name: "nl\nGET http://evil", Expression: "$response.header.X-H"},
		{Name: "é\\", Expression: "$response.header.X-I"},
		{Name: "tick", Expression: "$response.header.X-`#'$|"},
	}
	var params []model.Parameter
	for i, o := range headerOutputs {
		params = append(params, model.Parameter{Name: "X-Use-" + string(rune('A'+i)), In: "header", Value: "$steps.a.outputs." + o.Name})
	}
	// "a" + "b_c" and "a_b" + "c" both sanitise to a_b_c.
	params = append(params, model.Parameter{Name: "X-Other", In: "header", Value: "$steps.a_b.outputs.c"})
	out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "postItem", Outputs: headerOutputs},
		{StepID: "a_b", OperationID: "postItem", Outputs: []model.OutputEntry{{Name: "c", Expression: "$response.header.X-Other"}}},
		{StepID: "z", OperationID: "getItem", Parameters: params},
	}})
	assertHurlFmtCheckAccepts(t, out)
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "GET http://evil") {
			t.Errorf("an output name injected a request line\n%s", out)
		}
	}

	// Every header output is captured once, from its own header, under a
	// distinct variable: "my out" and "my_out" sanitise alike.
	captures := map[string]string{}
	for _, line := range strings.Split(stepBlock(t, out, "a"), "\n") {
		name, query, ok := strings.Cut(line, `: header "`)
		if ok {
			if prev, dup := captures[name]; dup {
				t.Errorf("variable %q captures both %q and %q", name, prev, query)
			}
			captures[name] = query
		}
	}
	if len(captures) != len(headerOutputs) {
		t.Errorf("%d header captures in step a, want %d\n%s", len(captures), len(headerOutputs), out)
	}
	assertContains(t, out, "header \"X-`#'$|\"\n")
	assertContains(t, out, `a_b_c: header "X-B"`+"\n")
	assertContains(t, out, `a_b_c_2: header "X-Other"`+"\n")
	z := stepBlock(t, out, "z")
	assertContains(t, z, "X-Use-A: {{a_default}}\n")
	assertContains(t, z, "X-Use-B: {{a_b_c}}\n")
	assertContains(t, z, "X-Use-D: {{a_my_out_2}}\n")
	assertContains(t, z, "X-Use-J: {{a_tick}}\n")
	assertContains(t, z, "X-Other: {{a_b_c_2}}\n")
}
