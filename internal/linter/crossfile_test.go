package linter

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

const tinyOpenAPI = `
openapi: "3.1.0"
info: { title: Tiny, version: "1.0.0" }
paths:
  /ping:
    get:
      operationId: ping
      responses: { "200": { description: ok } }
  /pong:
    post:
      operationId: pong
      responses: { "200": { description: ok } }
`

const arazzoSingleSource = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`

func setupArazzoProject(t *testing.T, arazzo, openapi string) (arazzoPath, basePath string) {
	t.Helper()
	dir := t.TempDir()
	arazzoPath = filepath.Join(dir, "shop.yaml")
	if err := os.WriteFile(arazzoPath, []byte(arazzo), 0o644); err != nil {
		t.Fatal(err)
	}
	if openapi != "" {
		if err := os.WriteFile(filepath.Join(dir, "openapi.yaml"), []byte(openapi), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return arazzoPath, dir
}

// Regression: an OpenAPI 3.0 Path Item may declare shared `parameters`
// (and summary/description/servers) alongside its operations. The linter
// must still extract the operationIds, not choke on the non-operation
// fields (an earlier version aborted the whole parse on the `parameters`
// sequence).
const openAPIWithPathLevelParams = `
openapi: "3.0.3"
info: { title: Tiny, version: "1.0.0" }
paths:
  /products/{productId}:
    summary: A single product
    description: Operations on one product.
    parameters:
      - name: productId
        in: path
        required: true
        schema: { type: string, pattern: '^p-[a-zA-Z0-9]+$' }
    get:
      operationId: getProduct
      responses: { "200": { description: ok } }
`

func TestCrossFileAcceptsPathLevelSharedParameters(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: getProduct
        successCriteria:
          - condition: $statusCode == 200
`
	_, base := setupArazzoProject(t, src, openAPIWithPathLevelParams)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	for _, issue := range issues {
		t.Errorf("unexpected finding (path-level parameters must be tolerated): %s", issue)
	}
}

func TestCrossFileAcceptsValidReference(t *testing.T) {
	_, base := setupArazzoProject(t, arazzoSingleSource, tinyOpenAPI)
	doc := mustParse(t, arazzoSingleSource)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	for _, issue := range issues {
		t.Errorf("unexpected finding: %s", issue)
	}
}

func TestCrossFileRejectsUnknownOperation(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: nope
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, `operation "nope" not found`) {
		t.Errorf("expected unknown-operation issue, got %v", issues)
	}
}

func TestCrossFileRejectsMissingSourceFile(t *testing.T) {
	_, base := setupArazzoProject(t, arazzoSingleSource, "") // openapi.yaml not written
	doc := mustParse(t, arazzoSingleSource)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, "file not found") {
		t.Errorf("expected file-not-found issue, got %v", issues)
	}
}

// When a source can't be loaded, step references against it should NOT
// produce a secondary "source not declared" message, the source error
// already informed the user. Regression for an earlier bug where an
// empty operation index produced sourceName="" downstream.
func TestCrossFileDoesNotReportRedundantSourceErrors(t *testing.T) {
	_, base := setupArazzoProject(t, arazzoSingleSource, "") // openapi.yaml not written
	doc := mustParse(t, arazzoSingleSource)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	for _, issue := range issues {
		if containsMessage([]Issue{issue}, `source "" is not declared`) {
			t.Errorf("unexpected secondary error: %s", issue)
		}
		if containsMessage([]Issue{issue}, `operation "ping" not found`) {
			t.Errorf("should not report missing op when source is unloaded: %s", issue)
		}
	}
}

func TestCrossFileRejectsHTTPSURLByDefault(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: https://api.example.com/openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: ping
`
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, t.TempDir(), oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, "--allow-remote") {
		t.Errorf("expected HTTPS rejection hinting --allow-remote, got %v", issues)
	}
}

func TestCrossFileResolvesHTTPSSourceWhenAllowed(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, tinyOpenAPI)
	}))
	t.Cleanup(srv.Close)
	src := fmt.Sprintf(`
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: %s/openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: ping
      - stepId: b
        operationId: nope
`, srv.URL)
	doc := mustParse(t, src)
	remote := oasresolver.DefaultRemoteOptions()
	remote.Allow = true
	remote.Transport = srv.Client().Transport
	issues := lintCrossFile(t.Context(), doc, t.TempDir(), remote)
	if len(issues) != 1 || !containsMessage(issues, `operation "nope" not found`) {
		t.Errorf("want only the unknown-operation issue, got %v", issues)
	}
}

func TestCrossFileRequiresQualifiedFormWithMultipleSources(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: other
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: ping
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, "unqualified operationId") {
		t.Errorf("expected qualified-form requirement, got %v", issues)
	}
}

func TestCrossFileAcceptsQualifiedForm(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: other
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: $sourceDescriptions.api.ping
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	for _, issue := range issues {
		t.Errorf("unexpected finding: %s", issue)
	}
}

func TestParseOperationRef(t *testing.T) {
	cases := []struct {
		ref       string
		source    string
		opID      string
		qualified bool
	}{
		{"ping", "", "ping", false},
		{"$sourceDescriptions.api.ping", "api", "ping", true},
		{"$sourceDescriptions.shop-api.list-products", "shop-api", "list-products", true},
	}
	for _, c := range cases {
		s, op, q := parseOperationRef(c.ref)
		if s != c.source || op != c.opID || q != c.qualified {
			t.Errorf("parseOperationRef(%q) = (%q, %q, %v), want (%q, %q, %v)",
				c.ref, s, op, q, c.source, c.opID, c.qualified)
		}
	}
}

func TestCrossFileResolvesOperationPath(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationPath: '{$sourceDescriptions.api.url}#/paths/~1ping/get'
        successCriteria:
          - condition: $statusCode == 200
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	for _, issue := range issues {
		t.Errorf("unexpected finding: %s", issue)
	}
}

func TestCrossFileRejectsBadOperationPaths(t *testing.T) {
	cases := []struct {
		name, ref, wantMsg string
	}{
		{
			name:    "malformed reference",
			ref:     "$sourceDescriptions.api.url#/paths/~1ping/get",
			wantMsg: "malformed operationPath",
		},
		{
			name:    "unknown source",
			ref:     "{$sourceDescriptions.ghost.url}#/paths/~1ping/get",
			wantMsg: `source description "ghost" which does not exist`,
		},
		{
			name:    "pointer not an operation",
			ref:     "{$sourceDescriptions.api.url}#/components/schemas/Pet",
			wantMsg: "does not address an operation",
		},
		{
			name:    "operation not in source",
			ref:     "{$sourceDescriptions.api.url}#/paths/~1ping/post",
			wantMsg: `no POST operation on path "/ping" in source "api"`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationPath: '` + tc.ref + `'
        successCriteria:
          - condition: $statusCode == 200
`
			_, base := setupArazzoProject(t, src, tinyOpenAPI)
			doc := mustParse(t, src)
			issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
			if !containsMessage(issues, tc.wantMsg) {
				t.Errorf("expected an issue containing %q, got %v", tc.wantMsg, issues)
			}
		})
	}
}

func TestCrossFileRejectsOperationRefsToNonOpenAPISource(t *testing.T) {
	// LoadAll skips non-openapi sources without a SourceResult, so
	// nothing else reports these references; the generators would emit
	// an __unresolved__ placeholder for both steps.
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationPath: '{$sourceDescriptions.other.url}#/paths/~1x/get'
      - stepId: b
        operationId: $sourceDescriptions.other.getX
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, `operationPath references source "other" of type "arazzo"`) {
		t.Errorf("expected non-openapi operationPath issue, got %v", issues)
	}
	if !containsMessage(issues, `operationId references source "other" of type "arazzo"`) {
		t.Errorf("expected non-openapi operationId issue, got %v", issues)
	}
}

func TestCrossFileRejectsMalformedQualifiedOperationID(t *testing.T) {
	for _, ref := range []string{"$sourceDescriptions.", "$sourceDescriptions..ping", "$sourceDescriptions.api", "$sourceDescriptions.api."} {
		t.Run(ref, func(t *testing.T) {
			src := strings.Replace(arazzoSingleSource, "operationId: ping", "operationId: '"+ref+"'", 1)
			_, base := setupArazzoProject(t, src, tinyOpenAPI)
			issues := lintCrossFile(t.Context(), mustParse(t, src), base, oasresolver.DefaultRemoteOptions())
			if !containsMessage(issues, "malformed operationId") {
				t.Errorf("expected malformed operationId issue, got %v", issues)
			}
		})
	}
}

func TestCrossFileRejectsQualifiedOperationIDOnUnknownSource(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationId: $sourceDescriptions.ghost.ping
`
	_, base := setupArazzoProject(t, src, tinyOpenAPI)
	doc := mustParse(t, src)
	issues := lintCrossFile(t.Context(), doc, base, oasresolver.DefaultRemoteOptions())
	if !containsMessage(issues, `operationId references source description "ghost" which does not exist`) {
		t.Errorf("expected unknown-source issue, got %v", issues)
	}
}

func TestCrossFileChecksSyntaxWithoutBasePath(t *testing.T) {
	src := strings.Replace(arazzoSingleSource, "operationId: ping", "operationId: $sourceDescriptions.nope.ping", 1)
	doc := mustParse(t, src)
	if issues := lintCrossFile(t.Context(), doc, "", oasresolver.DefaultRemoteOptions()); !containsMessage(issues, `source description "nope" which does not exist`) {
		t.Errorf("want the unknown source reported without a base path, got %v", issues)
	}
}

func TestCrossFileAsyncAPISourceChecks(t *testing.T) {
	tests := []struct{ name, url, want string }{
		{"plain http", "http://user:secret@example.com/events.yaml", "plain HTTP"},
		{"directory", "./", "is a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Replace(asyncDoc, "url: ./events.asyncapi.yaml", "url: "+tt.url, 1)
			issues, err := LintFile(t.Context(), writeAsyncProject(t, src, false), oasresolver.DefaultRemoteOptions())
			if err != nil {
				t.Fatal(err)
			}
			if !containsMessage(issues, tt.want) {
				t.Errorf("want %q, got %v", tt.want, issues)
			}
			if containsMessage(issues, "secret") {
				t.Errorf("credentials leaked: %v", issues)
			}
		})
	}
}

// Spec 1.1.0, Step operationId: "If multiple (non arazzo type)
// sourceDescriptions are defined, then the operationId MUST be specified
// using a Runtime Expression": arazzo sources do not count.
func TestCrossFileShortOperationIDIgnoresArazzoSources(t *testing.T) {
	const (
		openapi        = "  - name: api\n    url: ./openapi.yaml\n    type: openapi\n"
		openapiNoType  = "  - name: api\n    url: ./openapi.yaml\n"
		otherOpenAPI   = "  - name: other\n    url: ./openapi.yaml\n    type: openapi\n"
		arazzoSource   = "  - name: flows\n    url: ./flows.arazzo.yaml\n    type: arazzo\n"
		asyncapiSource = "  - name: events\n    url: ./events.asyncapi.yaml\n    type: asyncapi\n"
	)
	tests := []struct {
		name, sources, operationID, want string // want "" means no finding
	}{
		{"openapi then arazzo", openapi + arazzoSource, "ping", ""},
		{"arazzo then openapi", arazzoSource + openapi, "ping", ""},
		{"untyped openapi and arazzo", openapiNoType + arazzoSource, "ping", ""},
		{"unknown operation resolved against the openapi source", arazzoSource + openapi, "nope", `operation "nope" not found in source "api"`},
		{"two openapi sources and arazzo", openapi + arazzoSource + otherOpenAPI, "ping", "unqualified operationId"},
		{"openapi and asyncapi", openapi + asyncapiSource, "ping", "unqualified operationId"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "arazzo: \"1.1.0\"\ninfo: { title: t, version: \"1.0.0\" }\nsourceDescriptions:\n" + tt.sources +
				"workflows:\n  - workflowId: wf\n    steps:\n      - stepId: a\n        operationId: " + tt.operationID + "\n"
			_, base := setupArazzoProject(t, src, tinyOpenAPI)
			issues := lintCrossFile(t.Context(), mustParse(t, src), base, oasresolver.DefaultRemoteOptions())
			if tt.want == "" {
				for _, issue := range issues {
					t.Errorf("unexpected finding: %s", issue)
				}
				return
			}
			if !containsMessage(issues, tt.want) {
				t.Errorf("want a finding containing %q, got %v", tt.want, issues)
			}
		})
	}
}
