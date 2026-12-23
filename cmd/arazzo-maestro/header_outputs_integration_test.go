//go:build integration

// Integration tests that run the real `hurl` and `k6` binaries on a
// workflow whose later step reuses response header outputs.
//
// Run with: go test -tags=integration ./cmd/arazzo-maestro/

package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

const headerOutputsOpenAPI = `openapi: "3.1.0"
info: { title: Widgets, version: "1.0.0" }
servers:
  - url: https://unused.example.com
paths:
  /widgets:
    post:
      operationId: createWidget
      responses: { "201": { description: created } }
  /widgets/{id}:
    get:
      operationId: getWidget
      parameters:
        - name: id
          in: path
          required: true
          schema: { type: string }
      responses: { "200": { description: ok } }
`

const headerOutputsArazzo = `arazzo: "1.0.1"
info: { title: t, summary: header outputs, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: chain
    summary: create then fetch with header outputs
    steps:
      - stepId: create
        operationId: createWidget
        outputs:
          reqId: $response.header.X-Request-Id
          loc: $response.header.location
          etag: $response.header.ETag
        successCriteria:
          - condition: $statusCode == 201
      - stepId: get
        operationId: getWidget
        parameters:
          - name: id
            in: path
            value: $steps.create.outputs.reqId
          - name: next
            in: query
            value: $steps.create.outputs.loc
          - name: If-Match
            in: header
            value: $steps.create.outputs.etag
          - name: X-Trace
            in: header
            value: trace-{$steps.create.outputs.reqId}
        successCriteria:
          - condition: $statusCode == 200
`

// headerOutputsServer answers the create step with three response
// headers and accepts the get step only when it carries each captured
// value; any other request is reported and answered 400.
func headerOutputsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/widgets":
			w.Header().Set("X-Request-Id", "req-7")
			w.Header().Set("Location", "/widgets/w-42")
			w.Header().Set("ETag", `"v1"`)
			w.WriteHeader(http.StatusCreated)
		case r.Method == http.MethodGet && r.URL.Path == "/widgets/req-7" &&
			r.URL.Query().Get("next") == "/widgets/w-42" &&
			r.Header.Get("If-Match") == `"v1"` &&
			r.Header.Get("X-Trace") == "trace-req-7":
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request: %s %s If-Match=%q X-Trace=%q (header outputs not chained?)",
				r.Method, r.URL.RequestURI(), r.Header.Get("If-Match"), r.Header.Get("X-Trace"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeHeaderOutputsWorkflow(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "openapi.yaml"), headerOutputsOpenAPI)
	path := filepath.Join(dir, "wf.arazzo.yaml")
	writeFile(t, path, headerOutputsArazzo)
	return path
}

func TestHurlChainsResponseHeaderOutputsAgainstMockServer(t *testing.T) {
	if _, err := exec.LookPath("hurl"); err != nil {
		t.Skip("hurl binary not in PATH; install with `brew install hurl`")
	}
	mock := headerOutputsServer(t)
	arazzoPath := writeHeaderOutputsWorkflow(t)
	outDir := filepath.Join(filepath.Dir(arazzoPath), "gen")
	if stdout, _, err := runCmd(t, "test", "gen", "e2e", arazzoPath, "-o", outDir); err != nil {
		t.Fatalf("test gen e2e failed: %v\n%s", err, stdout)
	}
	hurlFile := filepath.Join(outDir, "e2e", "hurl", "wf", "chain.hurl")
	out, err := exec.Command("hurl", "--test", "--variable", "baseUrl="+mock.URL, hurlFile).CombinedOutput()
	if err != nil {
		body, _ := os.ReadFile(hurlFile)
		t.Fatalf("`hurl --test` failed: %v\n--- generated hurl ---\n%s\n--- hurl output ---\n%s", err, body, out)
	}
}

func TestK6ChainsResponseHeaderOutputsAgainstMockServer(t *testing.T) {
	if _, err := exec.LookPath("k6"); err != nil {
		t.Skip("k6 binary not in PATH; install with `brew install k6`")
	}
	mock := headerOutputsServer(t)
	arazzoPath := writeHeaderOutputsWorkflow(t)
	outDir := filepath.Join(filepath.Dir(arazzoPath), "gen")
	if stdout, _, err := runCmd(t, "test", "gen", "perf", arazzoPath, "-o", outDir); err != nil {
		t.Fatalf("test gen perf failed: %v\n%s", err, stdout)
	}
	k6File := filepath.Join(outDir, "perf", "k6", "wf", "chain.k6.js")
	out, err := exec.Command("k6", "run", "--no-usage-report", "--quiet", "--no-color",
		"--vus", "1", "--iterations", "1",
		"-e", "BASE_URL="+mock.URL, k6File).CombinedOutput()
	if err != nil {
		body, _ := os.ReadFile(k6File)
		t.Fatalf("`k6 run` failed (header outputs not chained?): %v\n--- generated k6 ---\n%s\n--- k6 output ---\n%s", err, body, out)
	}
}
