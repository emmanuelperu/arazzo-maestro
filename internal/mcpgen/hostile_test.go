package mcpgen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// hostileStrings are values a JSON writer or a later HTML/JS embedding
// could mangle; each must come back byte for byte after decoding.
var hostileStrings = []string{
	`double "quoted" and 'single'`,
	`back\slash \\ and \n as text`,
	"line one\nline two\r\nline three\ttab",
	"</script><script>alert(1)</script>",
	"line separator paragraph",
	`looks like \uD800 and \u0000 escapes`,
	"Café ✓ 日本語 🚀",
	"{{baseUrl}} `tick` # hash & amp <lt> >gt",
	"",
}

func TestGenerateRoundTripsHostileStrings(t *testing.T) {
	for _, value := range hostileStrings {
		t.Run(value, func(t *testing.T) {
			name := "wf-" + value
			doc := &model.ArazzoDocument{Workflows: []model.Workflow{
				{WorkflowID: name, Summary: "s" + value, Description: "d" + value},
				{WorkflowID: "with-outputs", Outputs: []model.OutputEntry{{Name: "out" + value, Expression: "$steps.a.outputs.x"}}},
			}}
			tools, _ := generateTools(t, doc)
			if got := stringField(t, tools[0], "name"); got != name {
				t.Errorf("name = %q, want %q", got, name)
			}
			if got := stringField(t, tools[0], "title"); got != "s"+value {
				t.Errorf("title = %q, want %q", got, "s"+value)
			}
			if got := stringField(t, tools[0], "description"); got != "d"+value {
				t.Errorf("description = %q, want %q", got, "d"+value)
			}
			if got := stringField(t, tools[1], "description"); !strings.Contains(got, "out"+value) {
				t.Errorf("description %q does not carry the output name %q verbatim", got, "out"+value)
			}
		})
	}
}

const (
	// refBombChildEnv marks the child process that runs the ref bomb, so
	// an uncapped expansion is killed there instead of exhausting the
	// memory of the whole test binary.
	refBombChildEnv = "MCPGEN_REF_BOMB_CHILD"
	refBombDepth    = 30
	refBombMaxHeap  = 512 << 20
	refBombMaxBytes = 4 << 20
)

// refBombComponents chains depth components, each referring twice to
// the next one: inlined naively, c0 expands to 2^depth leaves.
func refBombComponents(depth int) map[string]any {
	components := map[string]any{fmt.Sprintf("c%d", depth): map[string]any{"type": "string"}}
	for i := range depth {
		next := map[string]any{"$ref": fmt.Sprintf("#/components/inputs/c%d", i+1)}
		components[fmt.Sprintf("c%d", i)] = map[string]any{
			"type":       "object",
			"properties": map[string]any{"a": next, "b": next},
		}
	}
	return components
}

func TestGenerateCapsComponentRefExpansion(t *testing.T) {
	if os.Getenv(refBombChildEnv) == "1" {
		runRefBomb(t)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGenerateCapsComponentRefExpansion$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), refBombChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("a %d-level ref bomb did not finish within 30s: $ref expansion is not capped\n%s", refBombDepth, out)
	}
	if err != nil {
		t.Fatalf("ref bomb run failed: %v\n%s", err, out)
	}
}

// runRefBomb runs in the child process. The inlining budget covers the
// whole document, not each workflow: a per-workflow budget lets 500
// workflows pointing at the same chain multiply the output (567 MB for
// a 57 KB document). Once the budget is spent, every later workflow
// keeps its $ref as is and is named in a warning.
func runRefBomb(t *testing.T) {
	go func() {
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > refBombMaxHeap {
				fmt.Fprintf(os.Stderr, "heap above %d MiB on a ref bomb: $ref expansion is not capped\n", refBombMaxHeap>>20)
				os.Exit(3)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	t.Run("deep chain spends the document budget", func(t *testing.T) {
		leafRef := map[string]any{"$ref": fmt.Sprintf("#/components/inputs/c%d", refBombDepth-1)}
		doc := &model.ArazzoDocument{
			Workflows: []model.Workflow{
				{WorkflowID: "before", InputsSchema: leafRef},
				{WorkflowID: "bomb", InputsSchema: map[string]any{"$ref": "#/components/inputs/c0"}},
				{WorkflowID: "after", InputsSchema: leafRef},
			},
			Components: model.Components{Inputs: refBombComponents(refBombDepth)},
		}
		out, warnings := generateRefBomb(t, doc)
		if !bytes.Contains(out, []byte(`"$ref": "#/components/inputs/c`)) {
			t.Errorf("refs past the expansion budget must be kept as is, none found")
		}
		for _, id := range []string{"bomb", "after"} {
			if !anyContains(warnings, fmt.Sprintf("%q", id)) {
				t.Errorf("want a warning naming workflow %q, got %q", id, warnings)
			}
		}
		if anyContains(warnings, `"before"`) {
			t.Errorf("%q runs before the budget is spent and must be inlined, got %q", "before", warnings)
		}

		schemas := toolSchemas(t, out)
		leaf := map[string]any{"type": "string"}
		wantBefore := map[string]any{"type": "object", "properties": map[string]any{"a": leaf, "b": leaf}}
		if got := schemas["before"]; !reflect.DeepEqual(got, wantBefore) {
			t.Errorf("before inputSchema = %v, want %v", got, wantBefore)
		}
		if got := schemas["after"]; !reflect.DeepEqual(got, leafRef) {
			t.Errorf("after inputSchema = %v, want the $ref kept as is %v: the budget is shared by the whole document", got, leafRef)
		}
	})

	t.Run("many workflows share one budget", func(t *testing.T) {
		const workflows, depth = 500, 22
		doc := &model.ArazzoDocument{Components: model.Components{Inputs: refBombComponents(depth)}}
		for i := range workflows {
			doc.Workflows = append(doc.Workflows, model.Workflow{
				WorkflowID:   fmt.Sprintf("wf-%03d", i),
				InputsSchema: map[string]any{"$ref": "#/components/inputs/c0"},
			})
		}
		out, warnings := generateRefBomb(t, doc)
		schemas := toolSchemas(t, out)
		if len(schemas) != workflows {
			t.Fatalf("want %d tools, got %d", workflows, len(schemas))
		}
		last := fmt.Sprintf("wf-%03d", workflows-1)
		if got, want := schemas[last], map[string]any{"$ref": "#/components/inputs/c0"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s inputSchema = %.200v, want the $ref kept as is %v", last, got, want)
		}
		for i := range workflows {
			if id := fmt.Sprintf("wf-%03d", i); !anyContains(warnings, fmt.Sprintf("%q", id)) {
				t.Errorf("want a warning naming workflow %q", id)
			}
		}
	})
}

// generateRefBomb runs Generate and checks the output stays small and
// fast whatever the document.
func generateRefBomb(t *testing.T, doc *model.ArazzoDocument) ([]byte, []string) {
	t.Helper()
	start := time.Now()
	out, warnings, err := Generate(doc, doc.Workflows)
	if err != nil {
		t.Fatalf("a ref bomb must degrade, not fail: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("Generate took %s on a ref bomb", elapsed)
	}
	if len(out) > refBombMaxBytes {
		t.Errorf("output is %d bytes, want at most %d", len(out), refBombMaxBytes)
	}
	return out, warnings
}

func toolSchemas(t *testing.T, out []byte) map[string]any {
	t.Helper()
	var list struct {
		Tools []struct {
			Name        string `json:"name"`
			InputSchema any    `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		t.Fatalf("output is not valid JSON: %v", err)
	}
	schemas := make(map[string]any, len(list.Tools))
	for _, tool := range list.Tools {
		schemas[tool.Name] = tool.InputSchema
	}
	return schemas
}
