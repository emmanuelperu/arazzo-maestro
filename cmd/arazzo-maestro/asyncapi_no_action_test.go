package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The Arazzo 1.1 Step Object does not require `action`, and the 1.1 schema
// refuses it next to operationPath (OAI#657): what makes a step an AsyncAPI
// step is the `type: asyncapi` of the source it targets.

const asyncNoActionSources = `sourceDescriptions:
  - name: ordersApi
    url: ./order-events-api.yaml
    type: openapi
  - name: eventAPI
    url: ./order-events-asyncapi.yaml
    type: asyncapi
`

const asyncOnlySource = `sourceDescriptions:
  - name: eventAPI
    url: ./order-events-asyncapi.yaml
    type: asyncapi
`

const placeOrderStep = `      - stepId: placeOrder
        operationId: $sourceDescriptions.ordersApi.placeOrder
        requestBody:
          contentType: application/json
          payload: { productId: 42, quantity: 1 }
        successCriteria:
          - condition: $statusCode == 202
`

// asyncNoActionCase is one way to target an AsyncAPI operation without
// declaring `action`. withHTTP adds an OpenAPI step before it, which must
// still produce its request.
type asyncNoActionCase struct {
	name     string
	sources  string
	target   string
	withHTTP bool
}

var asyncNoActionCases = []asyncNoActionCase{
	{"qualified operationId", asyncNoActionSources, "operationId: $sourceDescriptions.eventAPI.requestPayment", true},
	{"short operationId on the single source", asyncOnlySource, "operationId: requestPayment", false},
	{"operationPath", asyncNoActionSources, `operationPath: "{$sourceDescriptions.eventAPI.url}#/operations/requestPayment"`, true},
}

// writeAsyncNoActionDoc writes an Arazzo 1.1 document next to copies of
// the order-events OpenAPI and AsyncAPI examples and returns its path.
func writeAsyncNoActionDoc(t *testing.T, c asyncNoActionCase) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"order-events-api.yaml", "order-events-asyncapi.yaml"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(readFile(t, filepath.Join(examplesDir(t), name))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	steps := ""
	if c.withHTTP {
		steps = placeOrderStep
	}
	steps += "      - stepId: payOrder\n        " + c.target + "\n"
	doc := `arazzo: "1.1.0"
info: { title: Async without action, version: "1.0.0" }
` + c.sources + `workflows:
  - workflowId: pay
    steps:
` + steps
	path := filepath.Join(dir, "async-no-action.arazzo.yaml")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// stepBlock returns the generated text of one step: from its header to
// the next step header, or the end of the output.
func stepBlock(t *testing.T, out, header, nextHeader string) string {
	t.Helper()
	start := strings.Index(out, header)
	if start < 0 {
		t.Fatalf("output missing %q\n---\n%s", header, out)
	}
	block := out[start:]
	if end := strings.Index(block[len(header):], nextHeader); end >= 0 {
		block = block[:len(header)+end]
	}
	return block
}

func genE2E(t *testing.T, path string) string {
	t.Helper()
	out := t.TempDir()
	stdout, stderr, err := runCmd(t, "test", "gen", "e2e", path, "-o", out)
	if err != nil {
		t.Fatalf("test gen e2e failed: %v\n%s%s", err, stdout, stderr)
	}
	return readFile(t, filepath.Join(out, "e2e", "hurl", "async-no-action", "pay.hurl"))
}

func genPerf(t *testing.T, path string) string {
	t.Helper()
	out := t.TempDir()
	stdout, stderr, err := runCmd(t, "test", "gen", "perf", path, "-o", out)
	if err != nil {
		t.Fatalf("test gen perf failed: %v\n%s%s", err, stdout, stderr)
	}
	return readFile(t, filepath.Join(out, "perf", "k6", "async-no-action", "pay.k6.js"))
}

func TestGenE2ESkipsAsyncAPIStepWithoutAction(t *testing.T) {
	for _, c := range asyncNoActionCases {
		t.Run(c.name, func(t *testing.T) {
			got := genE2E(t, writeAsyncNoActionDoc(t, c))
			step := stepBlock(t, got, "# Step: payOrder", "# Step: ")
			if !strings.Contains(step, "# not supported: AsyncAPI step; no message sent or received, no request generated") {
				t.Errorf("payOrder should be skipped as an AsyncAPI step\n---\n%s", step)
			}
			for _, unwanted := range []string{"__unresolved__", "GET ", "POST ", "HTTP "} {
				if strings.Contains(step, unwanted) {
					t.Errorf("payOrder must emit no request, found %q\n---\n%s", unwanted, step)
				}
			}
			if c.withHTTP && !strings.Contains(got, "POST {{baseUrl}}/orders") {
				t.Errorf("the OpenAPI step must keep its request\n---\n%s", got)
			}
		})
	}
}

func TestGenPerfSkipsAsyncAPIStepWithoutAction(t *testing.T) {
	for _, c := range asyncNoActionCases {
		t.Run(c.name, func(t *testing.T) {
			got := genPerf(t, writeAsyncNoActionDoc(t, c))
			step := stepBlock(t, got, "// Step: payOrder", "// Step: ")
			if !strings.Contains(step, "// not supported: AsyncAPI step; no message sent or received, no request generated") {
				t.Errorf("payOrder should be skipped as an AsyncAPI step\n---\n%s", step)
			}
			for _, unwanted := range []string{"__unresolved__", "http.request("} {
				if strings.Contains(step, unwanted) {
					t.Errorf("payOrder must emit no request, found %q\n---\n%s", unwanted, step)
				}
			}
			if c.withHTTP && !strings.Contains(got, "http.request('POST', `${BASE_URL}/orders") {
				t.Errorf("the OpenAPI step must keep its request\n---\n%s", got)
			}
		})
	}
}

func TestViewMarkdownPresentsAsyncAPIStepWithoutActionAsAsync(t *testing.T) {
	for _, c := range asyncNoActionCases {
		t.Run(c.name, func(t *testing.T) {
			out := t.TempDir()
			if _, stderr, err := runCmd(t, "view", writeAsyncNoActionDoc(t, c), "-o", out, "--format", "markdown"); err != nil {
				t.Fatalf("view --format markdown failed: %v\n%s", err, stderr)
			}
			md := readMarkdown(t, out, "pay")
			step := md[strings.Index(md, "payOrder"):]
			if !strings.Contains(step, "AsyncAPI step") {
				t.Errorf("payOrder should be presented as an AsyncAPI step\n---\n%s", step)
			}
			if strings.Contains(step, "not resolved against a loaded OpenAPI source") {
				t.Errorf("payOrder must not be presented as an unresolved HTTP operation\n---\n%s", step)
			}
			if c.withHTTP && !strings.Contains(md, "POST /orders") {
				t.Errorf("the OpenAPI step must keep its method and path\n---\n%s", md)
			}
		})
	}
}

// Hostile AsyncAPI operation keys and colliding names (rule G6): the
// operation exists in the AsyncAPI document, so lint lets it through, and
// whatever its key holds, the step yields no request in either generator.
func TestGenSkipsAsyncAPIStepWithoutActionOnHostileOperation(t *testing.T) {
	cases := []struct{ name, key string }{
		{"hurl template", "pay{{baseUrl}}"},
		{"hash and quotes", `pay#'"ment`},
		{"backtick and js template", "pay`${__ENV.X}`"},
		{"dot dot slash", "../../pay/ment"},
		{"newline", "pay\nGET http://evil.test\nHTTP 200"},
		{"reserved word", "function"},
		{"non ascii", "payé支付"},
	}
	asyncapi := readFile(t, filepath.Join(examplesDir(t), "order-events-asyncapi.yaml"))
	if !strings.Contains(asyncapi, "\n  requestPayment:\n") {
		t.Fatal("order-events-asyncapi.yaml no longer declares operation requestPayment")
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			key := strconv.Quote(c.key)
			files := map[string]string{
				"order-events-api.yaml": readFile(t, filepath.Join(examplesDir(t), "order-events-api.yaml")),
				"events.yaml":           strings.Replace(asyncapi, "\n  requestPayment:\n", "\n  "+key+":\n", 1),
				"h.arazzo.yaml": `arazzo: "1.1.0"
info: { title: hostile, version: "1.0.0" }
sourceDescriptions:
  - name: ordersApi
    url: ./order-events-api.yaml
    type: openapi
  - name: orders-api_events
    url: ./events.yaml
    type: asyncapi
workflows:
  - workflowId: pay
    steps:
` + placeOrderStep + `      - stepId: payOrder
        operationId: ` + strconv.Quote("$sourceDescriptions.orders-api_events."+c.key) + "\n",
			}
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(dir, "h.arazzo.yaml")

			out := t.TempDir()
			if stdout, stderr, err := runCmd(t, "test", "gen", "e2e", path, "-o", out); err != nil {
				t.Fatalf("test gen e2e failed: %v\n%s%s", err, stdout, stderr)
			}
			hurl := readFile(t, filepath.Join(out, "e2e", "hurl", "h", "pay.hurl"))
			step := stepBlock(t, hurl, "# Step: payOrder", "# Step: ")
			if !strings.Contains(step, "# not supported: AsyncAPI step;") {
				t.Errorf("payOrder should be skipped as an AsyncAPI step\n---\n%s", step)
			}
			for _, line := range strings.Split(step, "\n") {
				if line != "" && !strings.HasPrefix(line, "#") {
					t.Errorf("payOrder must emit only comments, got line %q\n---\n%s", line, step)
				}
			}
			if !strings.Contains(hurl, "POST {{baseUrl}}/orders") {
				t.Errorf("the OpenAPI step must keep its request\n---\n%s", hurl)
			}

			out = t.TempDir()
			if stdout, stderr, err := runCmd(t, "test", "gen", "perf", path, "-o", out); err != nil {
				t.Fatalf("test gen perf failed: %v\n%s%s", err, stdout, stderr)
			}
			k6 := readFile(t, filepath.Join(out, "perf", "k6", "h", "pay.k6.js"))
			step = stepBlock(t, k6, "// Step: payOrder", "// Step: ")
			if !strings.Contains(step, "// not supported: AsyncAPI step;") {
				t.Errorf("payOrder should be skipped as an AsyncAPI step\n---\n%s", step)
			}
			if strings.Contains(step, "http.request(") || strings.Contains(step, "__unresolved__") {
				t.Errorf("payOrder must emit no request\n---\n%s", step)
			}
			if !strings.Contains(k6, "http.request('POST', `${BASE_URL}/orders") {
				t.Errorf("the OpenAPI step must keep its request\n---\n%s", k6)
			}
		})
	}
}
