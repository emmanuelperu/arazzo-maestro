package hurlgen

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

const shopSpec = `
openapi: "3.1.0"
info: { title: Shop, version: "1.0.0" }
servers:
  - url: https://api.shop.test
paths:
  /products:
    get:
      operationId: listProducts
      responses: { "200": { description: ok } }
  /products/{id}:
    get:
      operationId: getProduct
      responses: { "200": { description: ok } }
  /orders:
    post:
      operationId: createOrder
      responses: { "201": { description: created } }
`

const noServerSpec = `
openapi: "3.1.0"
info: { title: NoServer, version: "1.0.0" }
paths:
  /ping:
    get:
      operationId: ping
      responses: { "200": { description: ok } }
`

func loadSource(t *testing.T, spec string) *oasresolver.Source {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.yaml")
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	src, err := oasresolver.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return src
}

func assertContains(t *testing.T, out, want string) {
	t.Helper()
	if !strings.Contains(out, want) {
		t.Errorf("output missing %q\n--- output ---\n%s\n--- end ---", want, out)
	}
}

func assertNotContains(t *testing.T, out, want string) {
	t.Helper()
	if strings.Contains(out, want) {
		t.Errorf("output contains unwanted %q\n--- output ---\n%s\n--- end ---", want, out)
	}
}

func TestGenerateEmptyWorkflowProducesHeaderOnly(t *testing.T) {
	wf := model.Workflow{WorkflowID: "empty"}
	out, err := Generate(wf, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	assertContains(t, out, "# Workflow: empty")
	assertContains(t, out, "# Requires Hurl "+MinVersion+" or later.")
	assertNotContains(t, out, "# Step:")
}

func TestGenerateHeaderIncludesSummaryAndInputs(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "checkout",
		Summary:    "Buy a thing",
		Inputs: []model.InputProperty{
			{Name: "productId", Type: "string"},
			{Name: "qty", Type: "integer"},
		},
	}
	out := mustGenerate(t, wf, nil)
	assertContains(t, out, "# Workflow: checkout")
	assertContains(t, out, "# Buy a thing")
	assertContains(t, out, "# Inputs")
	assertContains(t, out, "- productId (string)")
	assertContains(t, out, "- qty (integer)")
	// The baseUrl variable is always advertised, even with no resolvable
	// source to supply a default.
	assertContains(t, out, "# Base URL (required)")
}

func TestGenerateDocumentsDefaultBaseURLFromServers(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	sources := map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	}
	out := mustGenerate(t, wf, sources)
	// The request line stays environment-agnostic...
	assertContains(t, out, "GET {{baseUrl}}/products")
	assertNotContains(t, out, "https://api.shop.test/products")
	// ...while the OpenAPI servers URL is surfaced as the documented default.
	assertContains(t, out, "default (OpenAPI servers): https://api.shop.test")
}

func TestGenerateResolvesShortFormOperationIDAgainstSingleSource(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	sources := map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	}
	out := mustGenerate(t, wf, sources)
	assertContains(t, out, "GET {{baseUrl}}/products")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateResolvesQualifiedOperationID(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "$sourceDescriptions.shop.listProducts"},
		},
	}
	sources := map[string]*oasresolver.Source{
		"shop":  loadSource(t, shopSpec),
		"other": loadSource(t, noServerSpec),
	}
	out := mustGenerate(t, wf, sources)
	assertContains(t, out, "GET {{baseUrl}}/products")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateFallsBackToPlaceholderWhenSourceMissing(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "$sourceDescriptions.unknown.listProducts"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# unresolved operationId: $sourceDescriptions.unknown.listProducts")
	assertContains(t, out, "{{baseUrl}}/__unresolved__/")
}

func TestGenerateFallsBackOnShortFormWithMultipleSources(t *testing.T) {
	// The linter rejects this case upstream; hurlgen still must not
	// crash and must produce a placeholder line so the file stays
	// valid Hurl.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop":  loadSource(t, shopSpec),
		"other": loadSource(t, noServerSpec),
	})
	assertContains(t, out, "# unresolved operationId: listProducts")
}

func TestGenerateFallsBackOnUnknownOperationID(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "ghost", OperationID: "noSuchOp"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# unresolved operationId: noSuchOp")
}

func TestGenerateFallsBackOnMalformedQualifiedRef(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "x", OperationID: "$sourceDescriptions.shop"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# unresolved operationId: $sourceDescriptions.shop")
}

func TestGenerateAcceptsNilSourcesMap(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "x", OperationID: "anything"},
		},
	}
	out, err := Generate(wf, nil)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	assertContains(t, out, "# unresolved operationId: anything")
}

func TestGenerateSubstitutesPathParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "get",
				OperationID: "getProduct",
				Parameters: []model.Parameter{
					{Name: "id", In: "path", Value: "p-001"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "GET {{baseUrl}}/products/p-001")
	assertNotContains(t, out, "{id}")
}

func TestGenerateSubstitutesPathParameterFromRuntimeExpression(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "get",
				OperationID: "getProduct",
				Parameters: []model.Parameter{
					{Name: "id", In: "path", Value: "$inputs.productId"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "GET {{baseUrl}}/products/{{productId}}")
}

func TestGenerateEmitsQueryAndHeaderParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "prev",
				OperationID: "listProducts",
				Outputs:     []model.OutputEntry{{Name: "next", Expression: "$response.body#/next"}},
			},
			{
				StepID:      "list",
				OperationID: "listProducts",
				Parameters: []model.Parameter{
					{Name: "Authorization", In: "header", Value: "Bearer x"},
					{Name: "limit", In: "query", Value: 10},
					{Name: "cursor", In: "query", Value: "$steps.prev.outputs.next"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "Authorization: Bearer x")
	assertContains(t, out, "[QueryStringParams]")
	assertContains(t, out, "limit: 10")
	assertContains(t, out, "cursor: {{prev_next}}")
}

func TestGenerateEmitsCookieAndQuerystringParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "session", In: "cookie", Value: "$inputs.token"},
				{Name: "theme", In: "cookie", Value: "dark"},
				{Name: "q", In: "querystring", Value: "a=1&b=2"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "GET {{baseUrl}}/products?a=1&b=2")
	assertContains(t, out, "[Cookies]\nsession: {{token}}\ntheme: dark\n")
}

func TestGenerateEmitsRequestBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{
					ContentType: "application/json",
					Payload:     "...payload...",
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "POST {{baseUrl}}/orders")
	assertContains(t, out, "# requestBody content-type: application/json")
	assertContains(t, out, "...payload...")
}

func TestGenerateMarshalsMapBodyAsJSON(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{
					ContentType: "application/json",
					Payload: map[string]any{
						"amount":   49.99,
						"currency": "EUR",
					},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, `"amount": 49.99`)
	assertContains(t, out, `"currency": "EUR"`)
	assertNotContains(t, out, "map[")
}

func TestGenerateTranslatesExprsInsideJSONBody(t *testing.T) {
	tests := []struct {
		name    string
		payload any
		want    []string
		notWant []string
	}{
		{
			name:    "flat object value",
			payload: map[string]any{"productId": "$inputs.productId", "quantity": 2},
			want:    []string{`"productId": "{{productId}}"`, `"quantity": 2`},
			notWant: []string{"$inputs.productId"},
		},
		{
			name:    "step output reference",
			payload: map[string]any{"cartId": "$steps.add-to-cart.outputs.cartId"},
			want:    []string{`"cartId": "{{add-to-cart_cartId}}"`},
		},
		{
			name:    "nested object",
			payload: map[string]any{"customer": map[string]any{"id": "$inputs.customerId"}},
			want:    []string{`"id": "{{customerId}}"`},
		},
		{
			name: "nested array",
			payload: map[string]any{"items": []any{
				"$inputs.productId",
				map[string]any{"ref": "$steps.list.outputs.first"},
			}},
			want: []string{`"{{productId}}"`, `"ref": "{{list_first}}"`},
		},
		{
			name:    "unrecognised expression form passes through",
			payload: map[string]any{"note": "$response.body#/x"},
			want:    []string{`"note": "$response.body#/x"`},
		},
		{
			name:    "raw string payload that is an expression",
			payload: "$inputs.rawBody",
			want:    []string{"{{rawBody}}"},
			notWant: []string{"$inputs.rawBody"},
		},
		{
			name:    "free text after the inputs prefix stays a literal",
			payload: map[string]any{"note": "$inputs.tax is included"},
			want:    []string{`"note": "$inputs.tax is included"`},
			notWant: []string{"{{tax is included}}"},
		},
		{
			name:    "dotted input sub-path stays a literal",
			payload: map[string]any{"name": "$inputs.user.name"},
			want:    []string{`"name": "$inputs.user.name"`},
			notWant: []string{"{{user.name}}"},
		},
		{
			name:    "dotted step output sub-path stays a literal",
			payload: map[string]any{"ref": "$steps.s.outputs.user.name"},
			want:    []string{`"ref": "$steps.s.outputs.user.name"`},
			notWant: []string{"{{s_user.name}}"},
		},
		{
			name:    "empty name after the inputs prefix stays a literal",
			payload: map[string]any{"id": "$inputs."},
			want:    []string{`"id": "$inputs."`},
		},
		{
			name:    "step reference without an outputs segment stays a literal",
			payload: map[string]any{"id": "$steps.foo.bar"},
			want:    []string{`"id": "$steps.foo.bar"`},
		},
		{
			name:    "expression embedded in surrounding text stays a literal",
			payload: map[string]any{"auth": "Bearer $inputs.productId"},
			want:    []string{`"auth": "Bearer $inputs.productId"`},
		},
		{
			name:    "literal sentinel-looking string does not steal the swap",
			payload: map[string]any{"a": "__arazzo_tpl_0__", "b": "$inputs.productId"},
			want:    []string{`"a": "__arazzo_tpl_0__"`, `"b": "{{productId}}"`},
		},
		{
			name:    "embedded braced expression is interpolated",
			payload: map[string]any{"auth": "Bearer {$inputs.token}", "ref": "order-{$steps.prev.outputs.id}"},
			want:    []string{`"auth": "Bearer {{token}}"`, `"ref": "order-{{prev_id}}"`},
		},
		{
			name:    "unrecognised braced expression stays a literal",
			payload: map[string]any{"note": "see {$response.body#/x}"},
			want:    []string{`"note": "see {$response.body#/x}"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{
				WorkflowID: "wf",
				Steps: []model.Step{
					// Producing steps: only outputs that will be captured
					// translate, so the fixtures declare them.
					{
						StepID:      "add-to-cart",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "cartId", Expression: "$response.body#/id"}},
					},
					{
						StepID:      "list",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "first", Expression: "$response.body#/items/0"}},
					},
					{
						StepID:      "prev",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "id", Expression: "$response.body#/id"}},
					},
					{
						StepID:      "s",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "user.name", Expression: "$response.body#/user/name"}},
					},
					{
						StepID:      "create",
						OperationID: "createOrder",
						RequestBody: &model.RequestBody{ContentType: "application/json", Payload: tt.payload},
					},
				},
			}
			out := mustGenerate(t, wf, map[string]*oasresolver.Source{
				"shop": loadSource(t, shopSpec),
			})
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			for _, nw := range tt.notWant {
				assertNotContains(t, out, nw)
			}
		})
	}
}

func TestGenerateUnquotesNonStringInputTemplatesInBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "qty", Type: "integer"},
			{Name: "productId", Type: "string"},
		},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload:     map[string]any{"quantity": "$inputs.qty", "productId": "$inputs.productId"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, `"quantity": {{qty}}`)
	assertContains(t, out, `"productId": "{{productId}}"`)
}

func TestGenerateKeepsLiteralTemplateLookingBodyStrings(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "qty", Type: "integer"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				// "label" is literal data that merely looks like a template:
				// escaped so Hurl does not substitute the qty variable.
				Payload: map[string]any{"label": "{{qty}}", "quantity": "$inputs.qty"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, `"label": "\u007b{qty}}"`)
	assertContains(t, out, `"quantity": {{qty}}`)
}

func TestGenerateTranslatesEmbeddedExprInParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "Authorization", In: "header", Value: "Bearer {$inputs.token}"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "Authorization: Bearer {{token}}")
}

func TestGenerateTranslatesEmbeddedExprInRawAndNonJSONBodies(t *testing.T) {
	mkwf := func(payload any) model.Workflow {
		return model.Workflow{
			WorkflowID: "wf",
			Steps: []model.Step{{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: payload},
			}},
		}
	}
	out := mustGenerate(t, mkwf("Bearer {$inputs.token}"), map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "Bearer {{token}}")

	out = mustGenerate(t, mkwf(map[string]any{"auth": "Bearer {$inputs.token}"}), map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "Bearer {{token}}")
}

func TestGenerateEscapesLiteralBracesInJSONBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "token", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload: map[string]any{
					"tpls":    []any{"use {{count}} items"},
					"{{key}}": "Bearer {$inputs.token}",
					"wrapped": "{{$inputs.token}}",
				},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, `"use \u007b{count}} items"`)
	assertContains(t, out, `"\u007b{key}}": "Bearer {{token}}"`)
	// A literal '{' right before an embedded expression stays literal.
	assertContains(t, out, `"wrapped": "\u007b{{token}}}"`)
	assertNotContains(t, out, "# warning: literal '{{'")
}

func TestGenerateWarnsOnLiteralBracesInRawBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{ContentType: "text/plain", Payload: "use {{count}} items"},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# warning: literal '{{' in the body is interpreted by Hurl templating at run time")
}

func TestGenerateFallsBackWhenJSONBodyUnmarshalable(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload:     map[string]any{"bad": math.NaN()},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "map[bad:NaN]")
}

func TestGenerateTranslatesExprsInNonJSONBodyDump(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "s",
				OperationID: "listProducts",
				Outputs:     []model.OutputEntry{{Name: "o", Expression: "$response.body#/id"}},
			},
			{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{
					ContentType: "text/plain",
					Payload: map[string]any{
						"id":   "$inputs.productId",
						"tags": []any{"$steps.s.outputs.o"},
					},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "{{productId}}")
	assertContains(t, out, "{{s_o}}")
	assertContains(t, out, `"id": "{{productId}}"`)
	assertNotContains(t, out, "map[")
}

func TestGenerateWritesJSONForUnknownContentType(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{
					ContentType: "application/x-mystery",
					Payload:     map[string]any{"k": "v"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# requestBody content-type: application/x-mystery")
	assertContains(t, out, "```\n{\n  \"k\": \"v\"\n}\n```\n")
}

func TestGenerateEmitsOutputsAsCaptures(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "first", Expression: "$response.body#/items/0/id"},
					{Name: "code", Expression: "$statusCode"},
					{Name: "weird", Expression: "$unknown.thing"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "[Captures]")
	// Capture names are namespaced by step id so the chain
	// $steps.list.outputs.first → {{list_first}} resolves.
	// Numeric JSON Pointer segments must be emitted as array
	// indexers [0] (not .0) to be valid JSONPath.
	assertContains(t, out, `list_first: jsonpath "$.items[0].id"`)
	assertContains(t, out, "list_code: status")
	assertContains(t, out, "# unsupported capture (not translated): weird: $unknown.thing")
}

func TestGenerateHandlesEmptyJSONPointerSegment(t *testing.T) {
	// Double-slash in the pointer produces an empty segment, i.e. the
	// "" key per RFC 6901; it must be bracket-quoted (a bare dot would
	// read as JSONPath recursive descent).
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "weird", Expression: "$response.body#/items//id"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, `list_weird: jsonpath "$.items[''].id"`)
}

func TestGenerateQuotesAndUnescapesJSONPointerSegments(t *testing.T) {
	// RFC 6901 escapes (~1 -> /, ~0 -> ~) are decoded, and segments
	// that are not plain identifiers are bracket-quoted so the
	// resulting JSONPath stays valid (a bare hyphen would parse as
	// subtraction).
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "uid", Expression: "$response.body#/user-id"},
					{Name: "path", Expression: "$response.body#/foo~1bar/q~0t"},
					{Name: "ver", Expression: "$response.body#/v2/2fa"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, `list_uid: jsonpath "$['user-id']"`)
	assertContains(t, out, `list_path: jsonpath "$['foo/bar']['q~t']"`)
	assertContains(t, out, `list_ver: jsonpath "$.v2['2fa']"`)
}

func TestGenerateFallsBackOnUnrepresentableJSONPointerSegments(t *testing.T) {
	// Hurl's jsonpath grammar offers no escape for quotes or
	// backslashes inside a bracket segment, so such keys degrade to
	// the unsupported-comment pattern instead of an invalid file.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "apos", Expression: "$response.body#/it's"},
					{Name: "quote", Expression: `$response.body#/a"b`},
					{Name: "bslash", Expression: `$response.body#/a\b`},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, `# unsupported capture (not translated): apos: $response.body#/it's`)
	assertContains(t, out, `# unsupported capture (not translated): quote: $response.body#/a"b`)
	assertContains(t, out, `# unsupported capture (not translated): bslash: $response.body#/a\b`)
}

func TestGenerateChainsStepCaptureToLaterStepReference(t *testing.T) {
	// The whole point of generating Hurl rather than a bag of
	// unrelated requests: a capture defined in step A must produce a
	// Hurl variable whose name matches what step B's reference
	// translation expects, otherwise hurl --test fails at runtime
	// with 'undefined variable'.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "auth",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "token", Expression: "$response.body#/token"},
				},
			},
			{
				StepID:      "use",
				OperationID: "createOrder",
				Parameters: []model.Parameter{
					{Name: "Authorization", In: "header", Value: "$steps.auth.outputs.token"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, `auth_token: jsonpath "$.token"`)
	assertContains(t, out, "Authorization: {{auth_token}}")
}

func TestGenerateTranslatesSuccessCriteriaToAsserts(t *testing.T) {
	tests := []struct {
		name      string
		crits     []string
		status    string
		asserts   []string
		unchecked []string
	}{
		{name: "single status equality is the status line", crits: []string{"$statusCode == 201"}, status: "HTTP 201"},
		{name: "status range", crits: []string{"$statusCode >= 500"}, asserts: []string{"status >= 500"}},
		{name: "two status equalities stay asserts", crits: []string{"$statusCode == 200", "$statusCode == 201"}, asserts: []string{"status == 200", "status == 201"}},
		{name: "string is case-insensitive", crits: []string{"$response.body#/status == 'OK'"}, asserts: []string{`jsonpath "$.status" matches /(?i)^OK$/`}},
		{name: "double-quoted string tolerated", crits: []string{`$response.body#/status != "REFUSED"`}, asserts: []string{`jsonpath "$.status" not matches /(?i)^REFUSED$/`}},
		{name: "string regex escaping", crits: []string{"$response.body#/p == 'a/b.c (x)'"}, asserts: []string{`jsonpath "$.p" matches /(?i)^a\/b\.c \(x\)$/`}},
		{name: "numeric ordering coerces", crits: []string{"$response.body#/totalPrice > 0"}, asserts: []string{`jsonpath "$.totalPrice" toFloat > 0`}},
		{name: "numeric equality", crits: []string{"$response.body#/items/0/qty == 2"}, asserts: []string{`jsonpath "$.items[0].qty" == 2`}},
		{name: "boolean", crits: []string{"$response.body#/paid == true"}, asserts: []string{`jsonpath "$.paid" == true`}},
		{name: "whole body null", crits: []string{"$response.body != null"}, asserts: []string{`jsonpath "$" != null`}},
		{name: "header", crits: []string{"$response.header.Content-Type == 'application/json'"}, asserts: []string{`header "Content-Type" matches /(?i)^application\/json$/`}},
		{name: "conjunction becomes one assert per operand", crits: []string{"$statusCode == 200 && $response.body#/status == 'OK'"}, asserts: []string{"status == 200", `jsonpath "$.status" matches /(?i)^OK$/`}},
		{name: "disjunction stays a comment", crits: []string{"$statusCode == 200 || $statusCode == 201"}, unchecked: []string{"# not checked: $statusCode == 200 || $statusCode == 201"}},
		{name: "conjunction with an untranslatable operand stays whole", crits: []string{"$statusCode == 200 && $response.body#/s > 'a'"}, unchecked: []string{"# not checked: $statusCode == 200 && $response.body#/s > 'a'"}},
		{name: "array literal stays a comment", crits: []string{"$response.body#/items != []"}, unchecked: []string{"# not checked: $response.body#/items != []"}},
		{name: "exponent stays a comment", crits: []string{"$response.body#/n > 1e3"}, unchecked: []string{"# not checked: $response.body#/n > 1e3"}},
		{name: "string ordering stays a comment", crits: []string{"$response.body#/s > 'a'"}, unchecked: []string{"# not checked: $response.body#/s > 'a'"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var crits []model.SuccessCriterion
			for _, c := range tt.crits {
				crits = append(crits, model.SuccessCriterion{Condition: c})
			}
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: crits}}}
			out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
			status := tt.status
			if status == "" {
				status = "HTTP *"
			}
			assertContains(t, out, "\n"+status+"\n")
			for _, a := range append(tt.asserts, tt.unchecked...) {
				assertContains(t, out, "\n"+a+"\n")
			}
			checked := len(tt.crits) - len(tt.unchecked)
			assertContains(t, out, fmt.Sprintf("# Success criteria: %d of %d checked", checked, len(tt.crits)))
			if len(tt.asserts)+len(tt.unchecked) == 0 {
				assertNotContains(t, out, "[Asserts]")
			}
		})
	}
}

func TestGenerateFallsBackToBaseUrlPlaceholderWhenServerMissing(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "ping", OperationID: "ping"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"noServer": loadSource(t, noServerSpec),
	})
	assertContains(t, out, "GET {{baseUrl}}/ping")
}

func TestGenerateRendersStepDescription(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				Description: "Get the catalog.\nUsed by the homepage.",
				OperationID: "listProducts",
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# Get the catalog.")
	assertContains(t, out, "# Used by the homepage.")
}

func TestGenerateSeparatesMultipleSteps(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "first", OperationID: "listProducts"},
			{StepID: "second", OperationID: "createOrder"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# Step: first")
	assertContains(t, out, "# Step: second")
	assertContains(t, out, "\n\n# Step: second")
}

func TestGenerateFlagsUntranslatableInlineExpr(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Parameters: []model.Parameter{
					{Name: "X-Method", In: "header", Value: "$method"},
					{Name: "trace", In: "query", Value: "id-{$request.header.x-id}"},
				},
				RequestBody: &model.RequestBody{
					ContentType: "application/json",
					Payload:     map[string]any{"self": "$self"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# unsupported expression (not translated): $method")
	assertContains(t, out, "# unsupported expression (not translated): $request.header.x-id")
	assertContains(t, out, "# unsupported expression (not translated): $self")
}

func TestGenerateDoesNotFlagTranslatableInlineExpr(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "prev",
				OperationID: "listProducts",
				Outputs:     []model.OutputEntry{{Name: "next", Expression: "$response.body#/next"}},
			},
			{
				StepID:      "list",
				OperationID: "listProducts",
				Parameters: []model.Parameter{
					{Name: "cursor", In: "query", Value: "$inputs.cursor"},
					{Name: "next", In: "query", Value: "$steps.prev.outputs.next"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertNotContains(t, out, "# unsupported expression")
}

func TestGenerateCapturesWholeResponseBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "all", Expression: "$response.body"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "[Captures]\nlist_all: jsonpath \"$\"\n")
}

func TestGenerateFlagsDottedInputNameInHurl(t *testing.T) {
	// Hurl reads {{user.id}} as member access on variable "user", so a
	// dotted name cannot be a Hurl variable: it is declined and flagged
	// rather than emitted as a template that resolves to the wrong var.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Parameters: []model.Parameter{
					{Name: "u", In: "query", Value: "$inputs.user.id"},
				},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# unsupported expression (not translated): $inputs.user.id")
	assertNotContains(t, out, "{{user.id}}")
}

const bodySpec = `
openapi: "3.1.0"
info: { title: B, version: "1.0.0" }
servers:
  - url: https://api.body.test
paths:
  /things:
    post:
      operationId: createThing
      requestBody:
        content:
          application/json:
            schema: { type: object }
      responses: { "201": { description: created } }
`

func TestGenerateDerivesContentTypeFromOperationWhenOmitted(t *testing.T) {
	// Arazzo omits contentType; the operation declares application/json only,
	// so the body must serialise as JSON (not a Go map dump) and a real
	// Content-Type header must reach the request.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createThing",
			RequestBody: &model.RequestBody{
				Payload: map[string]any{"name": "$inputs.n"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)})
	assertContains(t, out, "Content-Type: application/json")
	assertContains(t, out, "# requestBody content-type: application/json")
	assertContains(t, out, `"name": "{{n}}"`)
	assertNotContains(t, out, "map[")
}

func TestGenerateAppliesRequestBodyReplacements(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createThing",
			RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      map[string]any{"name": "original"},
				Replacements: []model.Replacement{{Target: "/name", Value: "INJECTED"}},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)})
	assertContains(t, out, `"name": "INJECTED"`)
	assertNotContains(t, out, "original")
	assertContains(t, out, `# replacement: /name = "INJECTED"`)
}

func TestGenerateScansPostReplacementPayload(t *testing.T) {
	src := loadSource(t, bodySpec)

	// A replacement that INJECTS an untranslatable inline expression must be
	// flagged: the scan runs on the post-replacement payload.
	injected := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID: "c", OperationID: "createThing",
			RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      map[string]any{"x": "literal"},
				Replacements: []model.Replacement{{Target: "/x", Value: "$method"}},
			},
		}},
	}
	out := mustGenerate(t, injected, map[string]*oasresolver.Source{"b": src})
	assertContains(t, out, "# unsupported expression (not translated): $method")

	// A replacement that REMOVES an untranslatable expression must not leave
	// a stale flag for an expression no longer in the body.
	removed := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID: "c", OperationID: "createThing",
			RequestBody: &model.RequestBody{
				ContentType:  "application/json",
				Payload:      map[string]any{"x": "$method"},
				Replacements: []model.Replacement{{Target: "/x", Value: "plain"}},
			},
		}},
	}
	out2 := mustGenerate(t, removed, map[string]*oasresolver.Source{"b": src})
	assertNotContains(t, out2, "# unsupported expression")
	assertContains(t, out2, `"x": "plain"`)
}

func TestGenerateResolvesOperationPath(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "get", OperationPath: "{$sourceDescriptions.shop.url}#/paths/~1products~1{id}/get",
				Parameters: []model.Parameter{{Name: "id", In: "path", Value: "p-1"}}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "GET {{baseUrl}}/products/p-1")
	// The OpenAPI servers URL still backs the documented default.
	assertContains(t, out, "default (OpenAPI servers): https://api.shop.test")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateFallsBackWhenOperationPathUnresolved(t *testing.T) {
	sources := map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)}
	cases := []struct {
		name, ref string
	}{
		{"unknown operation", "{$sourceDescriptions.shop.url}#/paths/~1nope/get"},
		{"unknown source", "{$sourceDescriptions.ghost.url}#/paths/~1products/get"},
		{"malformed reference", "$sourceDescriptions.shop.url#/paths/~1products/get"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wf := model.Workflow{
				WorkflowID: "wf",
				Steps:      []model.Step{{StepID: "broken", OperationPath: tc.ref}},
			}
			out := mustGenerate(t, wf, sources)
			assertContains(t, out, "# unresolved operationPath: "+tc.ref)
			// The placeholder names the step: the raw reference is not URL-safe.
			assertContains(t, out, "GET {{baseUrl}}/__unresolved__/broken")
		})
	}
}

func TestGenerateWorkflowStepEmitsNoRequest(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "delegate", Description: "Hand over to checkout", WorkflowID: "checkout",
				SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
				Outputs:         []model.OutputEntry{{Name: "orderId", Expression: "$response.body#/id"}}},
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	assertContains(t, out, "# Step: delegate")
	assertContains(t, out, "# Hand over to checkout")
	assertContains(t, out, `# not supported: this step invokes workflow "checkout" (workflowId); no request generated`)
	// The skipped step's outputs are named so a later {{delegate_orderId}}
	// reference failing at run time can be traced back here.
	assertContains(t, out, "# warning: outputs orderId are not captured")
	// No bogus placeholder request, no orphan asserts/captures for the
	// skipped step; the next step still generates normally.
	assertNotContains(t, out, "__unresolved__")
	assertNotContains(t, out, "[Captures]")
	assertContains(t, out, "GET {{baseUrl}}/products")
}

func TestGenerateAsyncStepEmitsNoRequest(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "place", OperationID: "$sourceDescriptions.events.placeOrder", Action: "send"},
			{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/orderConfirmed",
				Action: "receive", CorrelationID: "$inputs.correlationId", Timeout: 6000,
				Outputs:         []model.OutputEntry{{Name: "orderId", Expression: "$message.payload#/orderId"}},
				SuccessCriteria: []model.SuccessCriterion{{Condition: "$message.payload#/status == 'captured'"}}},
			{StepID: "list", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{
		"shop": loadSource(t, shopSpec),
	})
	// A message step emits nothing, so its criteria are not counted.
	assertContains(t, out, "# Success criteria: 1 of 1 checked\n")
	assertContains(t, out, "# not supported: AsyncAPI send step; no message sent or received, no request generated")
	assertContains(t, out, "# not supported: AsyncAPI receive step; no message sent or received, no request generated")
	assertContains(t, out, "# warning: outputs orderId are not captured")
	assertNotContains(t, out, "__unresolved__")
	assertNotContains(t, out, "[Captures]")
	assertContains(t, out, "GET {{baseUrl}}/products")
}

func TestGenerateComponentParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "pageSize", In: "query", Value: int64(20)},
				{Reference: "$components.parameters.ghost"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "[QueryStringParams]\npageSize: 20")
	assertContains(t, out, "# unresolved component reference (parameter dropped): $components.parameters.ghost")
}

func TestGenerateDropsUnresolvedParameterEntirely(t *testing.T) {
	// An unresolved reusable entry carrying stray inline keys must not
	// leak into the request: the dropped-comment and the writers agree.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Reference: "$inputs.pageSize", Name: "page", In: "query", Value: int64(5)},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# unresolved component reference (parameter dropped): $inputs.pageSize")
	assertNotContains(t, out, "page: 5")
}

func TestGenerateEmitsInheritedWorkflowParameters(t *testing.T) {
	// Workflow-level parameters are merged into steps by the parser;
	// the generator emits them like any other parameter.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "X-Api-Key", In: "header", Value: "k-1", Inherited: true},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "X-Api-Key: k-1")
}

func TestGenerateTranslatesTypedCriteria(t *testing.T) {
	tests := []struct {
		name string
		crit model.SuccessCriterion
		want []string // asserts; nil means the criterion stays a comment
	}{
		{name: "regex on status", crit: model.SuccessCriterion{Condition: `^2\d{2}$`, Context: "$statusCode", Type: "regex"}, want: []string{`status toString matches /^2\d{2}$/`}},
		{name: "regex on header", crit: model.SuccessCriterion{Condition: "json", Context: "$response.header.Content-Type", Type: "regex"}, want: []string{`header "Content-Type" matches /json/`}},
		{name: "regex on whole body escapes slashes", crit: model.SuccessCriterion{Condition: `a/b\/c`, Context: "$response.body", Type: "regex"}, want: []string{`body matches /a\/b\/c/`}},
		{name: "regex on body pointer guards null", crit: model.SuccessCriterion{Condition: "^ok$", Context: "$response.body#/status", Type: "regex"}, want: []string{`jsonpath "$.status" != null`, `jsonpath "$.status" toString matches /^ok$/`}},
		{name: "regex lookahead stays a comment", crit: model.SuccessCriterion{Condition: "^(?=a)", Context: "$response.body", Type: "regex"}},
		{name: "regex embedded expression stays a comment", crit: model.SuccessCriterion{Condition: "^({$inputs.p})$", Context: "$response.body", Type: "regex"}},
		{name: "regex unknown context stays a comment", crit: model.SuccessCriterion{Condition: "x", Context: "$inputs.p", Type: "regex"}},
		{name: "jsonpath", crit: model.SuccessCriterion{Condition: "$.pets[?@.price > 0]", Context: "$response.body", Type: "jsonpath"}, want: []string{`jsonpath "$.pets[?@.price > 0]" exists`}},
		{name: "jsonpath rfc9535", crit: model.SuccessCriterion{Condition: "$.pets[*]", Context: "$response.body", Type: "jsonpath", TypeVersion: "rfc9535"}, want: []string{`jsonpath "$.pets[*]" exists`}},
		{name: "jsonpath goessner stays a comment", crit: model.SuccessCriterion{Condition: "$.pets[0]", Context: "$response.body", Type: "jsonpath", TypeVersion: "draft-goessner-dispatch-jsonpath-00"}},
		{name: "jsonpath on a pointer context stays a comment", crit: model.SuccessCriterion{Condition: "$[0]", Context: "$response.body#/pets", Type: "jsonpath"}},
		{name: "xpath stays a comment", crit: model.SuccessCriterion{Condition: "/root", Context: "$response.body", Type: "xpath"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{tt.crit}}}}
			out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
			if tt.want == nil {
				assertContains(t, out, "\n# not checked: "+tt.crit.Describe()+"\n")
				assertContains(t, out, "# Success criteria: 0 of 1 checked")
				return
			}
			assertContains(t, out, "[Asserts]\n"+strings.Join(tt.want, "\n")+"\n")
			assertContains(t, out, "# Success criteria: 1 of 1 checked")
		})
	}
}

func TestGenerateDescribesTypedCriteriaAndRequiredInputs(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "username", Type: "string", Required: true},
			{Name: "pageSize", Type: "integer"},
		},
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: "$statusCode == 200"},
				{Condition: "$.pets[0].id == 1", Context: "$response.body", Type: "jsonpath", TypeVersion: "draft-goessner-dispatch-jsonpath-00"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "- username (string, required)")
	assertContains(t, out, "- pageSize (integer)")
	assertContains(t, out, "HTTP 200\n")
	assertContains(t, out, "# not checked: [jsonpath draft-goessner-dispatch-jsonpath-00] $.pets[0].id == 1  (context: $response.body)")
}

func TestGenerateNotesDottedInputNames(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "options.lang", Type: "string"}},
		Steps:      []model.Step{{StepID: "list", OperationID: "listProducts"}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "note: dotted input names cannot become Hurl variables")
}

func TestGenerateDerivedCapturesForPointerRefs(t *testing.T) {
	// The spec's own example shape: $steps.someStepId.outputs.pets#/0/id.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "pets", Expression: "$response.body#/items"},
					{Name: "body", Expression: "$response.body"},
				}},
			{StepID: "get", OperationID: "getProduct",
				Parameters: []model.Parameter{
					{Name: "id", In: "path", Value: "$steps.list.outputs.pets#/0/id"},
					{Name: "X-Total", In: "header", Value: "$steps.list.outputs.body#/meta/total"},
				}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	// The pointer folds into the source capture's jsonpath.
	assertContains(t, out, `list_pets_0_id: jsonpath "$.items[0].id"`)
	assertContains(t, out, `list_body_meta_total: jsonpath "$.meta.total"`)
	// References resolve to the derived variables.
	assertContains(t, out, "GET {{baseUrl}}/products/{{list_pets_0_id}}")
	assertContains(t, out, "X-Total: {{list_body_meta_total}}")
	assertNotContains(t, out, "unsupported expression")
}

func TestGenerateInputPointerStaysFlagged(t *testing.T) {
	// Hurl has no render-time sub-access on a variable (member access is
	// unrenderable and placeholder filters are silently ignored, both
	// verified against hurl 8.1.0), so the reference must stay visible.
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "opts", Type: "object"}},
		Steps: []model.Step{{
			StepID: "list", OperationID: "listProducts",
			Parameters: []model.Parameter{{Name: "Accept-Language", In: "header", Value: "$inputs.opts#/lang"}},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# unsupported expression (not translated): $inputs.opts#/lang")
	assertNotContains(t, out, "jsonpath \"$.lang\"}}")
}

func TestGeneratePointerRefOnNonBodyOutputStaysFlagged(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				Outputs: []model.OutputEntry{{Name: "code", Expression: "$statusCode"}}},
			{StepID: "get", OperationID: "getProduct",
				Parameters: []model.Parameter{{Name: "id", In: "path", Value: "$steps.list.outputs.code#/x"}}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	// A status capture has no JSON document to point into.
	assertContains(t, out, "# unsupported expression (not translated): $steps.list.outputs.code#/x")
}

func TestGenerateDerivedCaptureNameCollisionGetsSuffix(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				Outputs: []model.OutputEntry{
					{Name: "pets", Expression: "$response.body#/items"},
					// A real output whose capture name equals the derived name.
					{Name: "pets_0_id", Expression: "$response.body#/first"},
				}},
			{StepID: "get", OperationID: "getProduct",
				Parameters: []model.Parameter{{Name: "id", In: "path", Value: "$steps.list.outputs.pets#/0/id"}}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, `list_pets_0_id: jsonpath "$.first"`)
	assertContains(t, out, `list_pets_0_id_2: jsonpath "$.items[0].id"`)
	assertContains(t, out, "GET {{baseUrl}}/products/{{list_pets_0_id_2}}")
}

func TestGenerateWorkflowStepOutputRefsStayLiteral(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:     "A",
				WorkflowID: "other-wf",
				Outputs:    []model.OutputEntry{{Name: "token", Expression: "$response.body#/token"}},
			},
			{
				StepID:      "B",
				OperationID: "listProducts",
				Parameters:  []model.Parameter{{Name: "Authorization", In: "header", Value: "$steps.A.outputs.token"}},
			},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	// Step A emits no request and no [Captures]; a {{A_token}} template
	// would make hurl abort on an undefined variable.
	assertNotContains(t, out, "{{A_token}}")
	assertContains(t, out, "Authorization: $steps.A.outputs.token")
	assertContains(t, out, "# unsupported expression (not translated): $steps.A.outputs.token")
}

func TestGenerateDroppedParameterValueIsNotFlagged(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Reference: "$components.parameters.ghost", Value: "$method"},
			},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertContains(t, out, "# unresolved component reference (parameter dropped): $components.parameters.ghost")
	// The dropped entry's value is never serialised, so it must not be
	// flagged as an unsupported expression.
	assertNotContains(t, out, "# unsupported expression")
}

func TestGenerateWorkflowStepInheritedParametersDoNotWarn(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:     "sub",
			WorkflowID: "nested",
			Parameters: []model.Parameter{{Name: "api-key", In: "header", Value: "k", Inherited: true}},
		}},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	assertNotContains(t, out, "parameters are not forwarded")
}

func TestGenerateEmbeddedRefInsideDollarLeadingLiteral(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				Outputs: []model.OutputEntry{{Name: "pets", Expression: "$response.body#/items"}}},
			{StepID: "create", OperationID: "createOrder",
				RequestBody: &model.RequestBody{
					ContentType: "application/json",
					Payload:     map[string]any{"ref": "$ref-{$steps.list.outputs.pets#/0/id}"},
				}},
		},
	}
	out := mustGenerate(t, wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
	// The '$'-leading literal used to hide the embedded reference from
	// the pre-scan: no derived capture was planned while the serialiser
	// still tried to interpolate.
	assertContains(t, out, `list_pets_0_id: jsonpath "$.items[0].id"`)
	assertContains(t, out, `"ref": "$ref-{{list_pets_0_id}}"`)
}

func TestGenerateTurnsSelfRetryIntoOptions(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}, {Condition: "$response.body#/state == 'COMPLETED'"}}
	tests := []struct {
		name    string
		crits   []model.SuccessCriterion
		actions []model.FailureAction
		want    []string
		absent  []string
	}{
		{
			name:    "retry without stepId polls the step",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "notDone", Type: "retry", RetryAfter: 2, RetryLimit: 15, RetryLimitSet: true}},
			want:    []string{"GET {{baseUrl}}/products\n[Options]\nretry: 15\nretry-interval: 2000ms\n\nHTTP 200\n"},
			absent:  []string{"retry approximated"},
		},
		{
			name:    "default limit is one retry and no wait",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "once", Type: "retry", StepID: "list"}},
			want:    []string{"[Options]\nretry: 1\nretry-interval: 0ms\n"},
		},
		{
			name:    "fractional seconds become milliseconds",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "fast", Type: "retry", RetryAfter: 0.25}},
			want:    []string{"retry-interval: 250ms\n"},
		},
		{
			name:  "conditional retry is flagged as approximated",
			crits: ok200,
			actions: []model.FailureAction{{Name: "transient", Type: "retry", RetryLimit: 2, RetryLimitSet: true,
				Criteria: []model.SuccessCriterion{{Condition: "$statusCode >= 500"}}}},
			want: []string{"# retry approximated: Hurl retries on any failed assert, Arazzo only when $statusCode >= 500\n[Options]\nretry: 2\n"},
		},
		{
			name:    "nothing checked means nothing to retry on",
			crits:   []model.SuccessCriterion{{Condition: "$statusCode == 200 || $statusCode == 201"}},
			actions: []model.FailureAction{{Name: "poll", Type: "retry"}},
			want:    []string{`# not retried: onFailure "poll", no success criterion is checked`},
			absent:  []string{"[Options]"},
		},
		{
			name:    "explicit zero limit",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "never", Type: "retry", RetryLimit: 0, RetryLimitSet: true}},
			absent:  []string{"[Options]", "not retried"},
		},
		{
			name:    "retry targeting another step is out of scope",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "elsewhere", Type: "retry", StepID: "other"}},
			absent:  []string{"[Options]", "not retried"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: tt.crits, OnFailure: tt.actions}}}
			out, err := Generate(wf, map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)})
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			for _, a := range tt.absent {
				assertNotContains(t, out, a)
			}
		})
	}
}

func TestGenerateUsesOneBaseURLPerSource(t *testing.T) {
	sources := map[string]*oasresolver.Source{"shop-api": loadSource(t, shopSpec), "health": loadSource(t, noServerSpec)}
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "list", OperationID: "$sourceDescriptions.shop-api.listProducts"},
		{StepID: "ping", OperationID: "$sourceDescriptions.health.ping"},
		{StepID: "lost", OperationID: "$sourceDescriptions.health.nope"},
	}}
	out, err := Generate(wf, sources)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, out, "# Base URLs (required, one per OpenAPI source): pass via `hurl --variable <name>=<endpoint>`\n"+
		"#   - baseUrl_shop_api (source shop-api), default (OpenAPI servers): https://api.shop.test\n"+
		"#   - baseUrl_health (source health)\n")
	assertContains(t, out, "\nGET {{baseUrl_shop_api}}/products\n")
	assertContains(t, out, "\nGET {{baseUrl_health}}/ping\n")
	assertContains(t, out, "\nGET {{baseUrl_health}}/__unresolved__/$sourceDescriptions.health.nope\n")
	assertNotContains(t, out, "{{baseUrl}}")

	// One source among several declared keeps the single variable.
	single := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "ping", OperationID: "$sourceDescriptions.health.ping"}}}
	out, err = Generate(single, sources)
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, out, "\nGET {{baseUrl}}/ping\n")

	// Two names that sanitise alike would silently share a host.
	sources["shop_api"] = loadSource(t, noServerSpec)
	wf.Steps[1].OperationID = "$sourceDescriptions.shop_api.ping"
	if _, err := Generate(wf, sources); err == nil || !strings.Contains(err.Error(), "baseUrl_shop_api") {
		t.Fatalf("want a collision error naming baseUrl_shop_api, got %v", err)
	}
}

const securedSpec = `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
servers: [ { url: https://api.secured.test } ]
security: [ { bearerAuth: [] } ]
paths:
  /orders:
    get: { operationId: listOrders, responses: { "200": { description: ok } } }
  /search:
    get: { operationId: search, security: [ { apiKey: [] } ], responses: { "200": { description: ok } } }
  /login:
    post: { operationId: login, security: [], responses: { "200": { description: ok } } }
components:
  securitySchemes:
    bearerAuth: { type: http, scheme: bearer }
    apiKey: { type: apiKey, in: query, name: api_key }
`

func TestGenerateSendsCredentialsFromSecuritySchemes(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "login", OperationID: "login"},
		{StepID: "list", OperationID: "listOrders"},
		{StepID: "find", OperationID: "search"},
		{StepID: "mine", OperationID: "listOrders", Parameters: []model.Parameter{{Name: "Authorization", In: "header", Value: "Bearer fixed"}}},
	}}
	out, err := Generate(wf, map[string]*oasresolver.Source{"api": loadSource(t, securedSpec)})
	if err != nil {
		t.Fatal(err)
	}
	assertContains(t, out, "#   - bearerAuth (string, required)\n#   - apiKey (string, required)\n")
	assertContains(t, out, "# Step: list\n# credential: Authorization from security scheme bearerAuth (http bearer), input bearerAuth\nGET {{baseUrl}}/orders\nAuthorization: Bearer {{bearerAuth}}\n")
	assertContains(t, out, "[QueryStringParams]\napi_key: {{apiKey}}\n")
	assertContains(t, out, "# Step: mine\nGET {{baseUrl}}/orders\nAuthorization: Bearer fixed\n")
	assertContains(t, out, "# Step: login\nPOST {{baseUrl}}/login\n")
}

func TestGenerateSendsEachSourceCredentialUnderItsOwnVariable(t *testing.T) {
	spec := `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
security: [ { bearerAuth: [] } ]
paths:
  /ping:
    get: { operationId: ping, responses: { "200": { description: ok } } }
components:
  securitySchemes:
    bearerAuth: { type: http, scheme: bearer }
`
	sources := map[string]*oasresolver.Source{"1api": loadSource(t, spec), "2api": loadSource(t, spec)}
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "first", OperationID: "$sourceDescriptions.1api.ping"},
		{StepID: "second", OperationID: "$sourceDescriptions.2api.ping"},
	}}
	out := mustGenerate(t, wf, sources)

	assertNotContains(t, out, "credential not sent:")
	sent := regexp.MustCompile(`(?m)^Authorization: Bearer \{\{([A-Za-z_][A-Za-z0-9_]*)\}\}$`).FindAllStringSubmatch(out, -1)
	if len(sent) != 2 || sent[0][1] == sent[1][1] {
		t.Fatalf("want two Authorization headers reading distinct variables, got %v in:\n%s", sent, out)
	}
	if sent[0][1] != "bearerAuth" {
		t.Errorf("first source variable = %s; want bearerAuth", sent[0][1])
	}
	for _, m := range sent {
		assertContains(t, out, "#   - "+m[1]+" (string, required)\n")
	}
}

func mustGenerate(t *testing.T, wf model.Workflow, sources map[string]*oasresolver.Source) string {
	t.Helper()
	out, err := Generate(wf, sources)
	if err != nil {
		t.Fatal(err)
	}
	return out
}
