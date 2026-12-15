package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// mcpTool is one decoded entry of the tools array; raw fields let a
// test tell an omitted key from an empty one.
type mcpTool map[string]json.RawMessage

func (tool mcpTool) str(t *testing.T, key string) string {
	t.Helper()
	raw, ok := tool[key]
	if !ok {
		t.Fatalf("tool has no %q key: %v", key, tool)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("tool %q is not a string: %s", key, raw)
	}
	return s
}

func (tool mcpTool) inputSchema(t *testing.T) any {
	t.Helper()
	var schema any
	if err := json.Unmarshal(tool["inputSchema"], &schema); err != nil {
		t.Fatalf("inputSchema missing or invalid: %v (%v)", err, tool)
	}
	return schema
}

// readMCPTools decodes path as a tools/list result and returns its tools.
func readMCPTools(t *testing.T, path string) []mcpTool {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("expected %s to be written: %v", path, err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatalf("%s is not valid JSON: %v\n%s", path, err, b)
	}
	if len(top) != 1 || top["tools"] == nil {
		t.Fatalf("want a tools/list result with only a tools key, got %s", b)
	}
	var tools []mcpTool
	if err := json.Unmarshal(top["tools"], &tools); err != nil {
		t.Fatalf("tools is not an array of objects: %v\n%s", err, b)
	}
	return tools
}

func toolByName(t *testing.T, tools []mcpTool, name string) mcpTool {
	t.Helper()
	for _, tool := range tools {
		if tool.str(t, "name") == name {
			return tool
		}
	}
	t.Fatalf("no tool named %q", name)
	return nil
}

func decodeJSON(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("bad expected JSON %q: %v", s, err)
	}
	return v
}

// writeMCPDoc writes an Arazzo document named fileName next to a copy
// of the shop OpenAPI contract, with workflowsBlock under `workflows:`
// and componentsBlock under `components:` (omitted when empty).
func writeMCPDoc(t *testing.T, fileName, workflowsBlock, componentsBlock string) string {
	t.Helper()
	dir := t.TempDir()
	oas, err := os.ReadFile(filepath.Join(examplesDir(t), "shop-openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shop-openapi.yaml"), oas, 0o600); err != nil {
		t.Fatal(err)
	}
	doc := `arazzo: "1.0.1"
info:
  title: MCP
  version: "1.0.0"
sourceDescriptions:
  - name: shop-api
    url: ./shop-openapi.yaml
    type: openapi
workflows:
` + workflowsBlock
	if componentsBlock != "" {
		doc += "components:\n" + componentsBlock
	}
	src := filepath.Join(dir, fileName)
	if err := os.WriteFile(src, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return src
}

const mcpStep = `    steps:
      - stepId: list
        operationId: listProducts
        successCriteria:
          - condition: $statusCode == 200
`

// viewMCP runs view --format mcp on src into a fresh directory and
// returns the decoded tools and stderr.
func viewMCP(t *testing.T, src string, extra ...string) ([]mcpTool, string) {
	t.Helper()
	out := t.TempDir()
	args := append([]string{"view", src, "-o", out, "--format", "mcp"}, extra...)
	_, stderr, err := runCmd(t, args...)
	if err != nil {
		t.Fatalf("view --format mcp failed: %v\n%s", err, stderr)
	}
	name := strings.TrimSuffix(filepath.Base(src), ".arazzo.yaml") + ".mcp-tools.json"
	return readMCPTools(t, filepath.Join(out, name)), stderr
}

func TestViewMCPWritesOneToolsFilePerDocument(t *testing.T) {
	tmp := t.TempDir()
	stdout, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "-o", tmp, "--format", "mcp")
	if err != nil {
		t.Fatalf("view --format mcp failed: %v", err)
	}
	out := filepath.Join(tmp, "shop.mcp-tools.json")
	if stdout != "wrote "+out+"\n" {
		t.Errorf("stdout = %q, want a single %q line", stdout, "wrote "+out)
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if want := []string{"shop.mcp-tools.json"}; !slices.Equal(names, want) {
		t.Errorf("output dir holds %v, want only %v", names, want)
	}

	tools := readMCPTools(t, out)
	if len(tools) != 2 {
		t.Fatalf("want one tool per workflow (2), got %d", len(tools))
	}
	if got := tools[0].str(t, "name"); got != "happy-path-checkout" {
		t.Errorf("first tool = %q, want happy-path-checkout (document order)", got)
	}
	if got := tools[1].str(t, "name"); got != "payment-refused-path" {
		t.Errorf("second tool = %q, want payment-refused-path", got)
	}
	if got := tools[0].str(t, "title"); got != "Browse, add to cart and pay successfully" {
		t.Errorf("title = %q, want the workflow summary", got)
	}
	desc := tools[0].str(t, "description")
	if !strings.HasPrefix(desc, "Lists the product catalog, adds a product to the cart") {
		t.Errorf("description must start with the workflow description, got %q", desc)
	}
	for _, output := range []string{"totalSpent", "transactionId"} {
		if !strings.Contains(desc, output) {
			t.Errorf("description must list output %q, got %q", output, desc)
		}
	}
}

func TestViewMCPNamesTheFileAfterTheDocument(t *testing.T) {
	workflows := "  - workflowId: wf\n" + mcpStep
	// The base name follows arazzoBaseName, as test gen does: the
	// .arazzo.yml suffix is stripped like .arazzo.yaml, and a name with an
	// empty stem is kept whole instead of producing a hidden file.
	cases := []struct{ input, want string }{
		{"shop.arazzo.yaml", "shop.mcp-tools.json"},
		{"flows.yaml", "flows.mcp-tools.json"},
		{"flows.yml", "flows.mcp-tools.json"},
		{"flows.json", "flows.mcp-tools.json"},
		{"flows.arazzo.yml", "flows.mcp-tools.json"},
		{".yaml", ".yaml.mcp-tools.json"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			src := writeMCPDoc(t, tc.input, workflows, "")
			out := t.TempDir()
			stdout, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "mcp")
			if err != nil {
				t.Fatalf("view --format mcp failed: %v\n%s", err, stderr)
			}
			path := filepath.Join(out, tc.want)
			if _, err := os.Stat(path); err != nil {
				t.Errorf("want %s written: %v", tc.want, err)
			}
			if want := "wrote " + path + "\n"; stdout != want {
				t.Errorf("stdout = %q, want %q", stdout, want)
			}
			if _, err := os.Stat(filepath.Join(out, ".mcp-tools.json")); err == nil {
				t.Errorf("a hidden .mcp-tools.json must never be written")
			}
		})
	}
}

func TestViewMCPKeepsTheInputsSchemaAsAuthored(t *testing.T) {
	src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: wf
    summary: Order a product
    inputs:
      type: object
      description: What to order
      required: [productId]
      properties:
        productId:
          type: string
          description: Catalog id
          default: p-001
          pattern: "^p-[0-9]+$"
        quantity:
          type: integer
          minimum: 1
          default: 2
        options:
          type: array
          items:
            type: string
            enum: [gift, express]
`+mcpStep, "")
	tools, stderr := viewMCP(t, src)
	if stderr != "" {
		t.Errorf("no warning expected, got %q", stderr)
	}
	want := decodeJSON(t, `{
		"type": "object",
		"description": "What to order",
		"required": ["productId"],
		"properties": {
			"productId": {"type": "string", "description": "Catalog id", "default": "p-001", "pattern": "^p-[0-9]+$"},
			"quantity": {"type": "integer", "minimum": 1, "default": 2},
			"options": {"type": "array", "items": {"type": "string", "enum": ["gift", "express"]}}
		}
	}`)
	if got := tools[0].inputSchema(t); !reflect.DeepEqual(got, want) {
		t.Errorf("inputSchema = %v\nwant %v", got, want)
	}
}

func TestViewMCPUsesAnEmptyObjectSchemaWithoutInputs(t *testing.T) {
	src := writeMCPDoc(t, "doc.arazzo.yaml", "  - workflowId: wf\n"+mcpStep, "")
	tools, _ := viewMCP(t, src)
	want := decodeJSON(t, `{"type": "object", "additionalProperties": false}`)
	if got := tools[0].inputSchema(t); !reflect.DeepEqual(got, want) {
		t.Errorf("inputSchema = %v, want %v", got, want)
	}
}

func TestViewMCPOmitsEmptyKeysAndOutputSchema(t *testing.T) {
	src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: bare
`+mcpStep+`  - workflowId: outputs-only
`+mcpStep+`    outputs:
      orderId: $steps.list.outputs.id
      total: $steps.list.outputs.total
`, "")
	tools, _ := viewMCP(t, src)
	bare := toolByName(t, tools, "bare")
	for _, key := range []string{"title", "description"} {
		if _, ok := bare[key]; ok {
			t.Errorf("%s must be omitted when empty: %v", key, bare)
		}
	}
	outputsOnly := toolByName(t, tools, "outputs-only")
	if _, ok := outputsOnly["title"]; ok {
		t.Errorf("title must be omitted without a summary: %v", outputsOnly)
	}
	desc := outputsOnly.str(t, "description")
	if first, second := strings.Index(desc, "orderId"), strings.Index(desc, "total"); first < 0 || second < first {
		t.Errorf("description must list the output names in order, got %q", desc)
	}
	for _, tool := range tools {
		if _, ok := tool["outputSchema"]; ok {
			t.Errorf("no outputSchema expected, got %v", tool)
		}
	}
}

func TestViewMCPInlinesComponentInputsRefs(t *testing.T) {
	src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: wf
    inputs:
      $ref: '#/components/inputs/order'
`+mcpStep, `  inputs:
    order:
      type: object
      required: [quantity]
      properties:
        quantity:
          type: integer
        address:
          $ref: '#/components/inputs/address'
    address:
      type: object
      properties:
        city:
          type: string
          default: Lille
`)
	tools, stderr := viewMCP(t, src)
	if stderr != "" {
		t.Errorf("no warning expected for local component refs, got %q", stderr)
	}
	want := decodeJSON(t, `{
		"type": "object",
		"required": ["quantity"],
		"properties": {
			"quantity": {"type": "integer"},
			"address": {"type": "object", "properties": {"city": {"type": "string", "default": "Lille"}}}
		}
	}`)
	if got := tools[0].inputSchema(t); !reflect.DeepEqual(got, want) {
		t.Errorf("inputSchema = %v\nwant %v", got, want)
	}
}

func TestViewMCPKeepsOtherRefsAndWarns(t *testing.T) {
	src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: external
    inputs:
      $ref: './schemas.json#/Order'
`+mcpStep+`  - workflowId: nested
    inputs:
      type: object
      properties:
        customer:
          $ref: '#/components/schemas/Customer'
`+mcpStep, "")
	tools, stderr := viewMCP(t, src)

	if got, want := toolByName(t, tools, "external").inputSchema(t), decodeJSON(t, `{"$ref": "./schemas.json#/Order"}`); !reflect.DeepEqual(got, want) {
		t.Errorf("external inputSchema = %v, want the $ref kept as is %v", got, want)
	}
	wantNested := decodeJSON(t, `{"type": "object", "properties": {"customer": {"$ref": "#/components/schemas/Customer"}}}`)
	if got := toolByName(t, tools, "nested").inputSchema(t); !reflect.DeepEqual(got, wantNested) {
		t.Errorf("nested inputSchema = %v, want %v", got, wantNested)
	}

	for _, c := range []struct{ workflow, ref string }{
		{"external", "./schemas.json#/Order"},
		{"nested", "#/components/schemas/Customer"},
	} {
		if !hasWarningLine(stderr, c.workflow, c.ref) {
			t.Errorf("want a warning line naming workflow %q and ref %q, got %q", c.workflow, c.ref, stderr)
		}
	}
}

func TestViewMCPWarnsOnDiscouragedOrDuplicateToolNames(t *testing.T) {
	long := strings.Repeat("a", 129)
	src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: "place order"
`+mcpStep+`  - workflowId: "a/b"
`+mcpStep+`  - workflowId: "commande-validée"
`+mcpStep+`  - workflowId: "`+long+`"
`+mcpStep+`  - workflowId: dup
`+mcpStep+`  - workflowId: dup
`+mcpStep+`  - workflowId: Fine_name.v2-ok
`+mcpStep, "")
	out := t.TempDir()
	_, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "mcp")
	if err != nil {
		t.Fatalf("discouraged tool names must not fail the command: %v", err)
	}
	tools := readMCPTools(t, filepath.Join(out, "doc.mcp-tools.json"))
	if len(tools) != 7 {
		t.Errorf("want every tool written (7), got %d", len(tools))
	}
	for _, id := range []string{"place order", "a/b", "commande-validée", long, "dup"} {
		if !hasWarningLine(stderr, id) {
			t.Errorf("want a warning naming %q, got %q", id, stderr)
		}
	}
	if strings.Contains(stderr, "Fine_name.v2-ok") {
		t.Errorf("a conforming name must not be warned about, got %q", stderr)
	}
}

func TestViewMCPWorkflowFilterWritesOnlyThatTool(t *testing.T) {
	tools, _ := viewMCP(t, filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--workflow", "payment-refused-path")
	if len(tools) != 1 {
		t.Fatalf("want a single tool, got %d", len(tools))
	}
	if got := tools[0].str(t, "name"); got != "payment-refused-path" {
		t.Errorf("tool = %q, want payment-refused-path", got)
	}
}

func TestViewMCPWarnsOnIgnoredFlags(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	_, stderr, err := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "mcp",
		"--theme", "nope", "--themes", "/no/such/themes.yml", "--layout", "bogus", "--no-index")
	if err != nil {
		t.Fatalf("ignored flags must not fail the mcp output: %v", err)
	}
	for _, flag := range []string{"--theme", "--themes", "--layout", "--no-index"} {
		if !strings.Contains(stderr, "warning: "+flag+" is ignored with --format mcp\n") {
			t.Errorf("want a warning for %s, got %q", flag, stderr)
		}
	}
	if _, stderr, _ := runCmd(t, "view", src, "-o", t.TempDir(), "--format", "mcp"); stderr != "" {
		t.Errorf("no warning expected without those flags, got %q", stderr)
	}
}

func TestViewInvalidFormatNamesMCP(t *testing.T) {
	_, _, err := runCmd(t, "view", filepath.Join(examplesDir(t), "shop.arazzo.yaml"), "--format", "svg", "-o", t.TempDir())
	if err == nil {
		t.Fatal("expected error for invalid format")
	}
	for _, want := range []string{"html", "mermaid", "markdown", "mcp"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestViewMCPIsDeterministic(t *testing.T) {
	src := filepath.Join(examplesDir(t), "shop.arazzo.yaml")
	var outputs [][]byte
	for range 3 {
		dir := t.TempDir()
		if _, _, err := runCmd(t, "view", src, "-o", dir, "--format", "mcp"); err != nil {
			t.Fatalf("view --format mcp failed: %v", err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "shop.mcp-tools.json"))
		if err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, b)
	}
	for _, b := range outputs[1:] {
		if !bytes.Equal(outputs[0], b) {
			t.Fatalf("output differs between runs:\n%s\n---\n%s", outputs[0], b)
		}
	}
}

// hostileMCPStrings must each survive YAML parsing and JSON writing
// byte for byte.
var hostileMCPStrings = []string{
	`double "quoted" and 'single'`,
	`back\slash \\ and \n as text`,
	"line one\nline two\r\nline three\ttab",
	"</script><script>alert(1)</script>",
	"line separator paragraph",
	`looks like \uD800 and \u0000 escapes`,
	"Café ✓ 日本語 🚀",
	"{{baseUrl}} `tick` # hash & amp <lt> >gt",
}

// jsonScalar returns s as a double-quoted YAML scalar: JSON string syntax is
// valid YAML, escapes included.
func jsonScalar(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestViewMCPRoundTripsHostileStrings(t *testing.T) {
	for i, value := range hostileMCPStrings {
		t.Run(value, func(t *testing.T) {
			q := func(prefix string) string { return jsonScalar(t, prefix+value) }
			src := writeMCPDoc(t, "doc.arazzo.yaml", `  - workflowId: `+q("wf-")+`
    summary: `+q("s-")+`
    description: `+q("d-")+`
    inputs:
      type: object
      description: `+q("schema-")+`
      required: [`+q("p-")+`]
      properties:
        `+q("p-")+`:
          type: string
          description: `+q("pd-")+`
          default: `+q("default-")+`
          enum: [`+q("e-")+`]
`+mcpStep+`  - workflowId: with-outputs
`+mcpStep+`    outputs:
      `+q("out-")+`: $steps.list.outputs.id
`, "")
			tools, _ := viewMCP(t, src)
			tool := tools[0]
			for key, want := range map[string]string{"name": "wf-" + value, "title": "s-" + value, "description": "d-" + value} {
				if got := tool.str(t, key); got != want {
					t.Errorf("case %d %s = %q, want %q", i, key, got, want)
				}
			}
			want := map[string]any{
				"type":        "object",
				"description": "schema-" + value,
				"required":    []any{"p-" + value},
				"properties": map[string]any{
					"p-" + value: map[string]any{
						"type":        "string",
						"description": "pd-" + value,
						"default":     "default-" + value,
						"enum":        []any{"e-" + value},
					},
				},
			}
			if got := tool.inputSchema(t); !reflect.DeepEqual(got, want) {
				t.Errorf("inputSchema = %#v\nwant %#v", got, want)
			}
			if got := tools[1].str(t, "description"); !strings.Contains(got, "out-"+value) {
				t.Errorf("description %q does not carry the output name %q verbatim", got, "out-"+value)
			}
		})
	}
}

// hasWarningLine reports whether one stderr line is a warning that
// contains every part.
func hasWarningLine(stderr string, parts ...string) bool {
	for line := range strings.SplitSeq(stderr, "\n") {
		if !strings.HasPrefix(line, "warning:") {
			continue
		}
		matched := true
		for _, p := range parts {
			if !strings.Contains(line, p) {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// viewMCPRefBombChildEnv marks the child process that runs the ref
// bomb, so an uncapped expansion is killed there instead of exhausting
// the memory of the whole test binary.
const viewMCPRefBombChildEnv = "VIEW_MCP_REF_BOMB_CHILD"

func TestViewMCPCapsComponentRefExpansion(t *testing.T) {
	if os.Getenv(viewMCPRefBombChildEnv) == "1" {
		runViewMCPRefBomb(t)
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestViewMCPCapsComponentRefExpansion$", "-test.count=1", "-test.v")
	cmd.Env = append(os.Environ(), viewMCPRefBombChildEnv+"=1")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("view --format mcp on a ref bomb did not finish within 30s: $ref expansion is not capped\n%s", out)
	}
	if err != nil {
		t.Fatalf("ref bomb run failed: %v\n%s", err, out)
	}
}

// runViewMCPRefBomb runs in the child process. The inlining budget
// covers the whole document: 500 workflows pointing at the same chain
// must not each spend a fresh budget.
func runViewMCPRefBomb(t *testing.T) {
	const maxHeap = 512 << 20
	go func() {
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > maxHeap {
				fmt.Fprintf(os.Stderr, "heap above %d MiB on a ref bomb: $ref expansion is not capped\n", maxHeap>>20)
				os.Exit(3)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()

	t.Run("deep chain", func(t *testing.T) {
		workflow := "  - workflowId: bomb\n    inputs:\n      $ref: '#/components/inputs/c0'\n" + mcpStep
		stderr, b := viewMCPRefBomb(t, workflow, refBombYAML(30))
		if !hasWarningLine(stderr, `"bomb"`) {
			t.Errorf("want a warning line naming workflow %q, got %q", "bomb", stderr)
		}
		if !bytes.Contains(b, []byte(`"$ref": "#/components/inputs/c`)) {
			t.Errorf("refs past the expansion budget must be kept as is, none found")
		}
	})

	t.Run("many workflows share one budget", func(t *testing.T) {
		const workflows = 500
		var block strings.Builder
		for i := range workflows {
			fmt.Fprintf(&block, "  - workflowId: wf-%03d\n    inputs:\n      $ref: '#/components/inputs/c0'\n%s", i, mcpStep)
		}
		stderr, _ := viewMCPRefBomb(t, block.String(), refBombYAML(22))
		for _, id := range []string{"wf-000", fmt.Sprintf("wf-%03d", workflows-1)} {
			if !hasWarningLine(stderr, `"`+id+`"`) {
				t.Errorf("want a warning line naming workflow %q", id)
			}
		}
	})
}

// refBombYAML chains depth components, each referring twice to the
// next one: inlined naively, c0 expands to 2^depth leaves.
func refBombYAML(depth int) string {
	var components strings.Builder
	components.WriteString("  inputs:\n")
	for i := range depth {
		fmt.Fprintf(&components, "    c%d:\n      type: object\n      properties:\n        a: {$ref: '#/components/inputs/c%d'}\n        b: {$ref: '#/components/inputs/c%d'}\n", i, i+1, i+1)
	}
	fmt.Fprintf(&components, "    c%d:\n      type: string\n", depth)
	return components.String()
}

// viewMCPRefBomb runs view --format mcp and checks it exits 0, fast,
// with a small valid tools file; it returns stderr and the file.
func viewMCPRefBomb(t *testing.T, workflowsBlock, componentsBlock string) (string, []byte) {
	t.Helper()
	const maxBytes = 4 << 20
	src := writeMCPDoc(t, "bomb.arazzo.yaml", workflowsBlock, componentsBlock)
	out := t.TempDir()
	start := time.Now()
	_, stderr, err := runCmd(t, "view", src, "-o", out, "--format", "mcp")
	if err != nil {
		t.Fatalf("a ref bomb must degrade with a warning and exit 0, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("view --format mcp took %s on a ref bomb", elapsed)
	}
	path := filepath.Join(out, "bomb.mcp-tools.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("want %s written: %v", path, err)
	}
	if len(b) > maxBytes {
		t.Errorf("%s is %d bytes, want at most %d", path, len(b), maxBytes)
	}
	readMCPTools(t, path)
	return stderr, b
}
