package k6gen

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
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

func shopSources(t *testing.T) map[string]*oasresolver.Source {
	t.Helper()
	return map[string]*oasresolver.Source{"shop": loadSource(t, shopSpec)}
}

func gen(t *testing.T, wf model.Workflow, sources map[string]*oasresolver.Source, opts Options) string {
	t.Helper()
	out, err := Generate(wf, sources, opts)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	return out
}

func defaultOpts() Options {
	return Options{VUs: 1, Duration: "30s"}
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

func TestGenerateEmitsHeaderImportsAndDefaultFunc(t *testing.T) {
	wf := model.Workflow{WorkflowID: "empty", Summary: "Nothing here"}
	out := gen(t, wf, nil, defaultOpts())
	assertContains(t, out, "// Workflow: empty")
	assertContains(t, out, "// Requires k6 "+MinVersion+" or later.")
	assertContains(t, out, "// Nothing here")
	assertContains(t, out, "import http from 'k6/http';")
	assertContains(t, out, "import { check } from 'k6';")
	assertContains(t, out, "export default function () {")
	assertNotContains(t, out, "// Step:")
}

func TestGenerateBaseURLReadsEnvWithServersDefault(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "list", OperationID: "listProducts"}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const BASE_URL = __ENV.BASE_URL || "https://api.shop.test";`)
	// The default is documented in the header too.
	assertContains(t, out, "default (OpenAPI servers): https://api.shop.test")
	// The request stays environment-agnostic.
	assertContains(t, out, "${BASE_URL}/products")
	assertNotContains(t, out, "https://api.shop.test/products")
}

func TestGenerateBaseURLEmptyWhenNoServer(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "ping", OperationID: "ping"}},
	}
	out := gen(t, wf, map[string]*oasresolver.Source{"x": loadSource(t, noServerSpec)}, defaultOpts())
	assertContains(t, out, `const BASE_URL = __ENV.BASE_URL || "";`)
	assertContains(t, out, "${BASE_URL}/ping")
}

func TestGenerateWritesLoadProfile(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf"}
	out := gen(t, wf, nil, Options{VUs: 10, Duration: "30s"})
	assertContains(t, out, "export const options = {")
	assertContains(t, out, "vus: 10,")
	assertContains(t, out, `duration: "30s",`)
	// Only the default checks threshold when none are supplied.
	assertContains(t, out, "  thresholds: {\n    \"checks\": [\"rate==1\"],\n  },\n};")
}

func TestGenerateWritesThresholdsDeterministically(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf"}
	out := gen(t, wf, nil, Options{
		VUs:      5,
		Duration: "1m",
		Thresholds: map[string][]string{
			"http_req_failed":   {"rate<0.01"},
			"http_req_duration": {"p(95)<500", "p(99)<800"},
		},
	})
	assertContains(t, out, "thresholds: {")
	assertContains(t, out, `"http_req_duration": ["p(95)<500", "p(99)<800"],`)
	assertContains(t, out, `"http_req_failed": ["rate<0.01"],`)
	// Sorted: duration before failed.
	if i, j := strings.Index(out, "http_req_duration"), strings.Index(out, "http_req_failed"); i > j {
		t.Errorf("thresholds not sorted: duration at %d, failed at %d", i, j)
	}
}

func TestGenerateResolvesShortFormOperationID(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "list", OperationID: "listProducts"}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "const listRes = http.request('GET', `${BASE_URL}/products`, null, { headers: {} });")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateResolvesQualifiedOperationID(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "list", OperationID: "$sourceDescriptions.shop.listProducts"}},
	}
	out := gen(t, wf, map[string]*oasresolver.Source{
		"shop":  loadSource(t, shopSpec),
		"other": loadSource(t, noServerSpec),
	}, defaultOpts())
	assertContains(t, out, "http.request('GET', `${BASE_URL}/products`")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateFallsBackToPlaceholderWhenUnresolved(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "ghost", OperationID: "noSuchOp"}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unresolved operationId: noSuchOp")
	assertContains(t, out, "${BASE_URL}/__unresolved__/noSuchOp")
}

func TestGenerateAcceptsNilSourcesMap(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "x", OperationID: "anything"}},
	}
	out := gen(t, wf, nil, defaultOpts())
	assertContains(t, out, "// unresolved operationId: anything")
}

func TestGenerateSubstitutesPathParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "get",
			OperationID: "getProduct",
			Parameters:  []model.Parameter{{Name: "id", In: "path", Value: "p-001"}},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "${BASE_URL}/products/p-001")
	assertNotContains(t, out, "{id}")
}

func TestGenerateSubstitutesPathParameterFromRuntimeExpression(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "productId", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "get",
			OperationID: "getProduct",
			Parameters:  []model.Parameter{{Name: "id", In: "path", Value: "$inputs.productId"}},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "${BASE_URL}/products/${encodeURIComponent(productId)}")
}

func TestGenerateEmitsQueryAndHeaderParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "prev",
				OperationID: "createOrder",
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "${BASE_URL}/products?limit=10&cursor=${encodeURIComponent(prev_next)}")
	assertContains(t, out, `headers: { "Authorization": "Bearer x" }`)
}

func TestGenerateTranslatesEmbeddedExprInParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "token", Type: "string"}, {Name: "version", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "Authorization", In: "header", Value: "Bearer {$inputs.token}"},
				{Name: "v", In: "query", Value: "api-{$inputs.version}"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "\"Authorization\": `Bearer ${token}`")
	assertContains(t, out, "v=api-${encodeURIComponent(version)}")
}

func TestGenerateLeavesUndeclaredParamExprsAsLiterals(t *testing.T) {
	// Same rule as bodies: a parameter expression referencing nothing
	// declared must not become an undefined JS identifier.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "cursor", In: "query", Value: "$steps.ghost.outputs.next"},
				{Name: "X-Auth", In: "header", Value: "$inputs.ghost"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "cursor=%24steps.ghost.outputs.next")
	assertContains(t, out, `"X-Auth": "$inputs.ghost"`)
}

func TestGenerateLeavesUndeclaredEmbeddedURLExprAsLiteral(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "v", In: "query", Value: "api-{$inputs.ghost}"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "v=api-%7B%24inputs.ghost%7D")
}

func TestGenerateEscapesURLParamTextInsideTemplateLiteral(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "version", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "v", In: "query", Value: "a`b-{$inputs.version}"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "v=a%60b-${encodeURIComponent(version)}")
}

func TestGenerateEmitsCookieAndQuerystringParameters(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "token", Type: "string"}, {Name: "qs", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "session", In: "cookie", Value: "$inputs.token"},
				{Name: "theme", In: "cookie", Value: "dark"},
				{Name: "q", In: "querystring", Value: "$inputs.qs"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "${BASE_URL}/products?${qs}")
	assertContains(t, out, `cookies: { "session": token, "theme": "dark" }`)
}

func TestGenerateEmitsStringRequestBody(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: "raw-payload"},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// requestBody content-type: application/json")
	assertContains(t, out, `const createBody = "raw-payload";`)
	assertContains(t, out, "http.request('POST', `${BASE_URL}/orders`, createBody,")
}

func TestGenerateMarshalsMapBodyAsJSONAndStringifies(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload:     map[string]any{"currency": "EUR"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `"currency": "EUR"`)
	assertContains(t, out, "http.request('POST', `${BASE_URL}/orders`, JSON.stringify(createBody),")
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
			want:    []string{`"productId": productId,`, `"quantity": 2`},
			notWant: []string{`"$inputs.productId"`},
		},
		{
			name:    "step output reference is sanitised",
			payload: map[string]any{"cartId": "$steps.add-to-cart.outputs.cartId"},
			want:    []string{`"cartId": add_to_cart_cartId`},
		},
		{
			name:    "nested object",
			payload: map[string]any{"customer": map[string]any{"id": "$inputs.customerId"}},
			want:    []string{`"id": customerId`},
		},
		{
			name: "nested array",
			payload: map[string]any{"items": []any{
				"$inputs.productId",
				map[string]any{"ref": "$steps.list.outputs.first"},
			}},
			want: []string{"      productId,", `"ref": list_first`},
		},
		{
			name:    "unrecognised expression form stays a literal string",
			payload: map[string]any{"note": "$response.body#/x"},
			want:    []string{`"note": "$response.body#/x"`},
		},
		{
			name:    "raw string payload that is an expression",
			payload: "$inputs.rawBody",
			want:    []string{"const createBody = rawBody;"},
			notWant: []string{`"$inputs.rawBody"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{
				WorkflowID: "wf",
				Inputs: []model.InputProperty{
					{Name: "productId", Type: "string"},
					{Name: "customerId", Type: "string"},
					{Name: "rawBody", Type: "string"},
				},
				Steps: []model.Step{
					{
						StepID:      "add-to-cart",
						OperationID: "createOrder",
						Outputs:     []model.OutputEntry{{Name: "cartId", Expression: "$response.body#/cartId"}},
					},
					{
						StepID:      "list",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "first", Expression: "$response.body#/items/0/id"}},
					},
					{
						StepID:      "create",
						OperationID: "createOrder",
						RequestBody: &model.RequestBody{ContentType: "application/json", Payload: tt.payload},
					},
				},
			}
			out := gen(t, wf, shopSources(t), defaultOpts())
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			for _, nw := range tt.notWant {
				assertNotContains(t, out, nw)
			}
		})
	}
}

func TestGenerateLeavesUndeclaredOrMalformedBodyExprsAsLiterals(t *testing.T) {
	tests := []struct {
		name    string
		payload any
		want    []string
		notWant []string
	}{
		{
			name:    "free text after the inputs prefix",
			payload: map[string]any{"note": "$inputs.tax is included"},
			want:    []string{`"note": "$inputs.tax is included"`},
			notWant: []string{"tax_is_included"},
		},
		{
			name:    "dotted input sub-path",
			payload: map[string]any{"name": "$inputs.user.name"},
			want:    []string{`"name": "$inputs.user.name"`},
			notWant: []string{"user_name"},
		},
		{
			name:    "undeclared input",
			payload: map[string]any{"id": "$inputs.ghost"},
			want:    []string{`"id": "$inputs.ghost"`},
		},
		{
			name:    "forward step reference",
			payload: map[string]any{"cartId": "$steps.later.outputs.cartId"},
			want:    []string{`"cartId": "$steps.later.outputs.cartId"`},
			notWant: []string{`"cartId": later_cartId`},
		},
		{
			name:    "raw string payload referencing an undeclared input",
			payload: "$inputs.ghost",
			want:    []string{`const createBody = "$inputs.ghost";`},
		},
		{
			name:    "empty name after the inputs prefix",
			payload: map[string]any{"id": "$inputs."},
			want:    []string{`"id": "$inputs."`},
		},
		{
			name:    "step reference without an outputs segment",
			payload: map[string]any{"id": "$steps.foo.bar"},
			want:    []string{`"id": "$steps.foo.bar"`},
		},
		{
			name:    "dotted step output sub-path",
			payload: map[string]any{"ref": "$steps.later.outputs.a.b"},
			want:    []string{`"ref": "$steps.later.outputs.a.b"`},
		},
		{
			name:    "expression embedded in surrounding text",
			payload: map[string]any{"auth": "Bearer $inputs.user"},
			want:    []string{`"auth": "Bearer $inputs.user"`},
		},
		{
			name:    "literal sentinel-looking string does not steal the swap",
			payload: map[string]any{"a": "__arazzo_expr_0__", "z": "$inputs.user"},
			want:    []string{`"a": "__arazzo_expr_0__"`, `"z": user`},
		},
		{
			name:    "embedded braced expression becomes a template literal",
			payload: map[string]any{"auth": "Bearer {$inputs.user}"},
			want:    []string{"\"auth\": `Bearer ${user}`"},
		},
		{
			name:    "undeclared braced expression stays a literal",
			payload: map[string]any{"auth": "Bearer {$inputs.ghost}"},
			want:    []string{`"auth": "Bearer {$inputs.ghost}"`},
		},
		{
			name:    "template literal syntax in surrounding text is escaped",
			payload: map[string]any{"v": "a`b${c} {$inputs.user}"},
			want:    []string{"\"v\": `a\\`b\\${c} ${user}`"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{
				WorkflowID: "wf",
				Inputs:     []model.InputProperty{{Name: "user", Type: "object"}},
				Steps: []model.Step{
					{
						StepID:      "create",
						OperationID: "createOrder",
						RequestBody: &model.RequestBody{ContentType: "application/json", Payload: tt.payload},
					},
					{
						StepID:      "later",
						OperationID: "listProducts",
						Outputs:     []model.OutputEntry{{Name: "cartId", Expression: "$response.body#/cartId"}},
					},
				},
			}
			out := gen(t, wf, shopSources(t), defaultOpts())
			for _, w := range tt.want {
				assertContains(t, out, w)
			}
			for _, nw := range tt.notWant {
				assertNotContains(t, out, nw)
			}
		})
	}
}

func TestGenerateRendersStepDescription(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Description: "Browse the catalog\nfirst page only",
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "  // Browse the catalog\n  // first page only\n")
}

func TestGenerateBodyEdgeCases(t *testing.T) {
	bodyWf := func(payload any) model.Workflow {
		return model.Workflow{
			WorkflowID: "wf",
			Steps: []model.Step{{
				StepID:      "create",
				OperationID: "createOrder",
				RequestBody: &model.RequestBody{ContentType: "application/json", Payload: payload},
			}},
		}
	}
	t.Run("empty containers render as {} and []", func(t *testing.T) {
		out := gen(t, bodyWf(map[string]any{"obj": map[string]any{}, "arr": []any{}}), shopSources(t), defaultOpts())
		assertContains(t, out, `"obj": {}`)
		assertContains(t, out, `"arr": []`)
	})
	t.Run("unmarshalable map value falls back to a quoted literal", func(t *testing.T) {
		out := gen(t, bodyWf(map[string]any{"bad": math.NaN()}), shopSources(t), defaultOpts())
		assertContains(t, out, `const createBody = "map[bad:NaN]";`)
		assertNotContains(t, out, "JSON.stringify")
	})
	t.Run("unmarshalable array value falls back to a quoted literal", func(t *testing.T) {
		out := gen(t, bodyWf([]any{math.NaN()}), shopSources(t), defaultOpts())
		assertContains(t, out, `const createBody = "[NaN]";`)
		assertNotContains(t, out, "JSON.stringify")
	})
}

func TestGenerateSanitisesLeadingDigitIdentifiers(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "1st-id2", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{ContentType: "application/json", Payload: map[string]any{"id": "$inputs.1st-id2"}},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const _1st_id2 = __ENV["1st-id2"]`)
	assertContains(t, out, `"id": _1st_id2`)
}

func TestGenerateOmitsCheckWhenNoCriterionTranslates(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: "$response.body#/items != []"},
				{Condition: "$statusCode == abc"},
				{Condition: "$statusCode <="},
				{Condition: "$statusCode ~ 200"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// not checked: $statusCode == abc")
	assertContains(t, out, "// not checked: $statusCode <=")
	assertContains(t, out, "// Success criteria: 0 of 4 checked; the others stay `// not checked:` comments")
	assertNotContains(t, out, "check(")
	assertNotContains(t, out, "function bodyAt")
}

func TestGenerateTranslatesBodyAndHeaderCriteria(t *testing.T) {
	tests := []struct {
		cond, want string
	}{
		{"$response.body#/status == 'OK'", `sameText(bodyAt(r, "status"), "OK")`},
		{`$response.body#/status != "REFUSED"`, `bodyAt(r, "status") !== undefined && !sameText(bodyAt(r, "status"), "REFUSED")`},
		{"$response.body#/note == 'it''s'", `sameText(bodyAt(r, "note"), "it's")`},
		{"$response.body#/totalPrice > 0", `asNumber(bodyAt(r, "totalPrice")) > 0`},
		{"$response.body#/n <= 1e3", `asNumber(bodyAt(r, "n")) <= 1e3`},
		{"$response.body#/items/0/qty == 2", `bodyAt(r, "items.0.qty") === 2`},
		{"$response.body#/paid != true", `bodyAt(r, "paid") !== undefined && bodyAt(r, "paid") !== true`},
		{"$response.body != null", `bodyAt(r) !== undefined && bodyAt(r) !== null`},
		// "#/" addresses the empty-string key (RFC 6901), which gjson
		// reads as an empty path segment.
		{"$response.body#/ == 'x'", `sameText(bodyAt(r, ""), "x")`},
		{"$response.body#/a/ == 3", `bodyAt(r, "a.") === 3`},
		{"$response.header.Content-Type == 'application/json'", `sameText(headerOf(r, "Content-Type"), "application/json")`},
		{"$statusCode == 200 && $response.body#/status == 'OK'", `r.status === 200 && sameText(bodyAt(r, "status"), "OK")`},
	}
	for _, tt := range tests {
		t.Run(tt.cond, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
				StepID: "list", OperationID: "listProducts",
				SuccessCriteria: []model.SuccessCriterion{{Condition: tt.cond}},
			}}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			assertContains(t, out, "(r) => "+tt.want+",")
			assertContains(t, out, "// Response helpers")
			assertContains(t, out, "// Success criteria: 1 of 1 checked\n")
		})
	}
}

func TestGenerateKeepsStringOrderingAsComment(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "list", OperationID: "listProducts",
		SuccessCriteria: []model.SuccessCriterion{{Condition: "$response.body#/s > 'a'"}},
	}}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// not checked: $response.body#/s > 'a'")
}

func TestGenerateFallsBackOnUnknownQualifiedSource(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "ghost", OperationID: "$sourceDescriptions.ghost.listProducts"},
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unresolved operationId: $sourceDescriptions.ghost.listProducts")
	// defaultBaseURL skips the unresolvable step and documents the next one.
	assertContains(t, out, "https://api.shop.test")
}

func TestGenerateFallsBackOnMalformedQualifiedRef(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps:      []model.Step{{StepID: "s", OperationID: "$sourceDescriptions.bare"}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unresolved operationId: $sourceDescriptions.bare")
}

func TestGenerateRendersNonStringHeaderValue(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Parameters:  []model.Parameter{{Name: "X-Retry", In: "header", Value: 3}},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `"X-Retry": "3"`)
}

func TestJSIdentEmptyName(t *testing.T) {
	if got := jsIdent(""); got != "_" {
		t.Errorf("jsIdent(%q) = %q, want %q", "", got, "_")
	}
}

func TestJSDefaultUnmarshalableFallsBack(t *testing.T) {
	if got := jsDefault(math.NaN()); got != "''" {
		t.Errorf("jsDefault(NaN) = %q, want ''", got)
	}
}

func TestGenerateTranslatesStatusCodeCriteriaToChecks(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: "$statusCode == 200"},
				{Condition: "$statusCode != 500"},
				{Condition: "$response.body#/items != []"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "check(listRes, {")
	assertContains(t, out, `"list: $statusCode == 200": (r) => r.status === 200,`)
	assertContains(t, out, `"list: $statusCode != 500": (r) => r.status !== 500,`)
	// The non-status condition is not guessed at, only commented.
	assertContains(t, out, "// not checked: $response.body#/items != []")
}

func TestGenerateUnescapesAndEscapesJSONPointerForGJSON(t *testing.T) {
	// RFC 6901 escapes (~1 -> /, ~0 -> ~) are decoded and gjson
	// specials in the resulting key are backslash-escaped.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Outputs: []model.OutputEntry{
				{Name: "path", Expression: "$response.body#/foo~1bar/a.b/q~0t"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const list_path = listRes.json("foo\\/bar.a\\.b.q\\~t");`)
}

func TestGenerateEscapesGJSONSyntaxCharacters(t *testing.T) {
	// Keys containing gjson syntax characters (| # and the backslash
	// escape character itself) must be escaped or the lookup silently
	// resolves to nothing.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Outputs: []model.OutputEntry{
				{Name: "pipe", Expression: "$response.body#/a|b"},
				{Name: "hash", Expression: "$response.body#/a#b"},
				{Name: "bslash", Expression: `$response.body#/a\b`},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const list_pipe = listRes.json("a\\|b");`)
	assertContains(t, out, `const list_hash = listRes.json("a\\#b");`)
	assertContains(t, out, `const list_bslash = listRes.json("a\\\\b");`)
}

func TestGenerateEmitsCapturesNamespacedByStep(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			Outputs: []model.OutputEntry{
				{Name: "first", Expression: "$response.body#/items/0/id"},
				{Name: "code", Expression: "$statusCode"},
				{Name: "weird", Expression: "$unknown.thing"},
				{Name: "sel", Context: "$response.body", Selector: "$.a", SelectorType: "jsonpath"},
				{Name: "ptr", Context: "$response.body", Selector: "/items/0", SelectorType: "jsonpointer", SelectorVersion: "rfc6901"},
				{Name: "whole", Context: "$response.body", Selector: "", SelectorType: "jsonpointer"},
				{Name: "xml", Context: "$response.body", Selector: "/a", SelectorType: "xpath"},
				{Name: "frag", Context: "$response.body", Selector: "#/a", SelectorType: "jsonpointer"},
				{Name: "empty", Expression: "$response.body#/"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const list_ptr = listRes.json("items.0");`)
	assertContains(t, out, "const list_whole = listRes.json();")
	assertContains(t, out, "const list_xml = null; // unsupported: $response.body /a")
	assertContains(t, out, "const list_frag = null; // unsupported: $response.body #/a")
	assertContains(t, out, `const list_empty = listRes.json("");`)
	assertContains(t, out, `const list_first = listRes.json("items.0.id");`)
	assertContains(t, out, "const list_code = listRes.status;")
	assertContains(t, out, "const list_weird = null; // unsupported: $unknown.thing")
	assertContains(t, out, "const list_sel = null; // unsupported: $response.body $.a")
}

func TestGenerateChainsStepCaptureToLaterReference(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "auth",
				OperationID: "listProducts",
				Outputs:     []model.OutputEntry{{Name: "token", Expression: "$response.body#/token"}},
			},
			{
				StepID:      "use",
				OperationID: "createOrder",
				Parameters:  []model.Parameter{{Name: "Authorization", In: "header", Value: "$steps.auth.outputs.token"}},
			},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const auth_token = authRes.json("token");`)
	assertContains(t, out, `headers: { "Authorization": auth_token }`)
}

func TestGenerateSanitisesHyphenatedIdentifiers(t *testing.T) {
	// Arazzo step ids and input names allow hyphens, which are not valid
	// JS identifiers; the capture declaration and any later reference must
	// be sanitised to the SAME name or the script throws ReferenceError.
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{
				StepID:      "list-catalog",
				OperationID: "listProducts",
				Outputs:     []model.OutputEntry{{Name: "next-cursor", Expression: "$response.body#/next"}},
			},
			{
				StepID:      "use",
				OperationID: "listProducts",
				Parameters:  []model.Parameter{{Name: "cursor", In: "query", Value: "$steps.list-catalog.outputs.next-cursor"}},
			},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "const list_catalogRes = http.request(")
	assertContains(t, out, `const list_catalog_next_cursor = list_catalogRes.json("next");`)
	assertContains(t, out, "cursor=${encodeURIComponent(list_catalog_next_cursor)}")
}

func TestGenerateDeclaresInputsFromEnvWithDefault(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "productId", Type: "string", Default: "p-001"},
			{Name: "qty", Type: "integer"},
		},
	}
	out := gen(t, wf, nil, defaultOpts())
	assertContains(t, out, `const productId = __ENV["productId"] ?? "p-001";`)
	assertContains(t, out, `const qty = __ENV["qty"] === undefined ? '' : Number(__ENV["qty"]);`)
}

func TestGenerateSeparatesMultipleSteps(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "first", OperationID: "listProducts"},
			{StepID: "second", OperationID: "createOrder"},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// Step: first")
	assertContains(t, out, "// Step: second")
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unsupported expression (not translated): $method")
	assertContains(t, out, "// unsupported expression (not translated): $request.header.x-id")
	assertContains(t, out, "// unsupported expression (not translated): $self")
}

func TestGenerateDoesNotFlagTranslatableInlineExpr(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "cursor", Type: "string"}},
		Steps: []model.Step{
			{
				StepID:      "list",
				OperationID: "listProducts",
				Parameters: []model.Parameter{
					{Name: "cursor", In: "query", Value: "$inputs.cursor"},
				},
			},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertNotContains(t, out, "// unsupported expression")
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "const list_all = listRes.json();")
}

func TestGenerateTranslatesDottedInputName(t *testing.T) {
	// jsIdent sanitises "user.id" to user_id consistently on both the
	// declaration (read from __ENV["user.id"]) and the reference, so a
	// dotted input name is translatable in k6 without a marker.
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "user.id", Type: "string"}},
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const user_id = __ENV["user.id"]`)
	assertContains(t, out, "u=${encodeURIComponent(user_id)}")
	assertNotContains(t, out, "// unsupported expression")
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

func TestGenerateInjectsContentTypeHeaderWhenOmitted(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createThing",
			RequestBody: &model.RequestBody{
				Payload: map[string]any{"name": "value"},
			},
		}},
	}
	out := gen(t, wf, map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}, defaultOpts())
	assertContains(t, out, `"Content-Type": "application/json"`)
	assertContains(t, out, "// requestBody content-type: application/json")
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
	out := gen(t, wf, map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}, defaultOpts())
	assertContains(t, out, `"name": "INJECTED"`)
	assertNotContains(t, out, "original")
	assertContains(t, out, `// replacement: /name = "INJECTED"`)
}

func TestGenerateFlagsNonPointerReplacementTargets(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createThing",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload:     map[string]any{"name": "original"},
				Replacements: []model.Replacement{
					{Target: "", TargetSelectorType: "jsonpath", Value: "WHOLE"},
					{Target: "/name", TargetSelectorType: "xpath", Value: "XML"},
				},
			},
		}},
	}
	out := gen(t, wf, map[string]*oasresolver.Source{"b": loadSource(t, bodySpec)}, defaultOpts())
	assertContains(t, out, `"name": "original"`)
	assertContains(t, out, "// warning: replacement target \"\" not applied: jsonpath targets are not supported\n")
	assertContains(t, out, "// warning: replacement target \"/name\" not applied: xpath targets are not supported\n")
	assertNotContains(t, out, "did not resolve")
}

func TestGenerateResolvesOperationPath(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationPath: "{$sourceDescriptions.shop.url}#/paths/~1products/get"},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "http.request('GET', `${BASE_URL}/products`")
	assertNotContains(t, out, "__unresolved__")
}

func TestGenerateFallsBackWhenOperationPathUnresolved(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "broken", OperationPath: "{$sourceDescriptions.shop.url}#/paths/~1nope/get"},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unresolved operationPath: {$sourceDescriptions.shop.url}#/paths/~1nope/get")
	// The placeholder names the step: the raw reference is not URL-safe.
	assertContains(t, out, "${BASE_URL}/__unresolved__/broken")
}

func TestGenerateWorkflowStepEmitsNoRequest(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "delegate", WorkflowID: "checkout",
				Outputs: []model.OutputEntry{{Name: "orderId", Expression: "$response.body#/id"}}},
			{StepID: "list", OperationID: "listProducts"},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// Step: delegate")
	assertContains(t, out, `// not supported: this step invokes workflow "checkout" (workflowId); no request generated`)
	// The skipped step's outputs are named so a later reference staying
	// untranslated can be traced back here.
	assertContains(t, out, "// warning: outputs orderId are not captured")
	// No bogus placeholder request, no orphan captures for the skipped
	// step; the next step still generates normally.
	assertNotContains(t, out, "__unresolved__")
	assertNotContains(t, out, "const delegate_orderId")
	assertContains(t, out, "http.request('GET', `${BASE_URL}/products`")
}

func TestGenerateAsyncStepEmitsNoRequest(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "confirm", ChannelPath: "{$sourceDescriptions.events.url}#/channels/orderConfirmed",
				Action: "receive", Outputs: []model.OutputEntry{{Name: "orderId", Expression: "$message.payload#/orderId"}},
				SuccessCriteria: []model.SuccessCriterion{{Condition: "$message.payload#/status == 'captured'"}}},
			{StepID: "list", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}}},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	// A message step emits nothing, so its criteria are not counted.
	assertContains(t, out, "// Success criteria: 1 of 1 checked\n")
	assertContains(t, out, "// not supported: AsyncAPI receive step; no message sent or received, no request generated")
	assertContains(t, out, "// warning: outputs orderId are not captured")
	assertNotContains(t, out, "__unresolved__")
	assertNotContains(t, out, "const confirm_orderId")
	assertContains(t, out, "http.request('GET', `${BASE_URL}/products`")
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "${BASE_URL}/products?pageSize=20")
	assertContains(t, out, "// unresolved component reference (parameter dropped): $components.parameters.ghost")
}

func TestGenerateTranslatesRegexCriteria(t *testing.T) {
	tests := []struct {
		name string
		crit model.SuccessCriterion
		want string // predicate; "" means the criterion stays a comment
	}{
		{name: "status", crit: model.SuccessCriterion{Condition: `^2\d{2}$`, Context: "$statusCode", Type: "regex"}, want: `matchesRe(r.status, "^2\\d{2}$")`},
		{name: "header", crit: model.SuccessCriterion{Condition: "json", Context: "$response.header.Content-Type", Type: "regex"}, want: `matchesRe(headerOf(r, "Content-Type"), "json")`},
		{name: "whole body", crit: model.SuccessCriterion{Condition: "a/b", Context: "$response.body", Type: "regex"}, want: `matchesRe(r.body, "a/b")`},
		{name: "empty-key pointer", crit: model.SuccessCriterion{Condition: "^ok$", Context: "$response.body#/", Type: "regex"}, want: `matchesRe(bodyAt(r, ""), "^ok$")`},
		{name: "body pointer", crit: model.SuccessCriterion{Condition: "^ok$", Context: "$response.body#/items/0/status", Type: "regex"}, want: `matchesRe(bodyAt(r, "items.0.status"), "^ok$")`},
		{name: "non-capturing group", crit: model.SuccessCriterion{Condition: "^(?:a|b)$", Context: "$response.body", Type: "regex"}, want: `matchesRe(r.body, "^(?:a|b)$")`},
		{name: "inline flag stays a comment", crit: model.SuccessCriterion{Condition: "(?i)ok", Context: "$response.body", Type: "regex"}},
		{name: "unicode class stays a comment", crit: model.SuccessCriterion{Condition: `\pL+`, Context: "$response.body", Type: "regex"}},
		{name: "invalid pattern stays a comment", crit: model.SuccessCriterion{Condition: "(", Context: "$response.body", Type: "regex"}},
		{name: "embedded expression stays a comment", crit: model.SuccessCriterion{Condition: "^{$inputs.p}$", Context: "$response.body", Type: "regex"}},
		{name: "jsonpath stays a comment", crit: model.SuccessCriterion{Condition: "$.pets[*]", Context: "$response.body", Type: "jsonpath"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{tt.crit}}}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			if tt.want == "" {
				assertContains(t, out, "// not checked: "+tt.crit.Describe()+"\n")
				assertNotContains(t, out, "function matchesRe")
				return
			}
			assertContains(t, out, "(r) => "+tt.want+",")
			assertContains(t, out, "function matchesRe(v, src)")
			assertContains(t, out, "// Success criteria: 1 of 1 checked\n")
		})
	}
}

func TestGenerateTypedCriteriaAreNotTranslated(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "username", Type: "string", Required: true}},
		Steps: []model.Step{{
			StepID:      "list",
			OperationID: "listProducts",
			SuccessCriteria: []model.SuccessCriterion{
				{Condition: "$statusCode == 200", Type: "simple"},
				// A typed criterion is another mini-language even when its
				// condition superficially parses as a status check.
				{Condition: "$statusCode == 200", Context: "$response.body", Type: "xpath"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "- username (string, required)")
	assertContains(t, out, `"list: $statusCode == 200": (r) => r.status === 200,`)
	assertContains(t, out, "// not checked: [xpath] $statusCode == 200  (context: $response.body)")
}

func TestGenerateInputIdentCollisionIsSuffixed(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "user.name", Type: "string"},
			{Name: "user_name", Type: "string"},
		},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				Payload: map[string]any{
					"nested": "$inputs.user.name",
					"flat":   "$inputs.user_name",
				},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	// Each input keeps its own constant and environment variable; the
	// second declaration gets a suffixed identifier instead of silently
	// reading the first input's value.
	assertContains(t, out, `const user_name = __ENV["user.name"]`)
	assertContains(t, out, `const user_name_2 = __ENV["user_name"]`)
	assertContains(t, out, `// input "user_name": identifier user_name was already taken, declared as user_name_2`)
	// References translate by exact name to the right constant.
	assertContains(t, out, "\"nested\": user_name\n")
	assertContains(t, out, `"flat": user_name_2`)
}

func TestGenerateUndeclaredInputRefStaysLiteral(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "user_name", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				// "user.name" is not a declared input: it must not silently
				// bind to user_name just because the identifiers collide.
				Payload: map[string]any{"name": "$inputs.user.name"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `"name": "$inputs.user.name"`)
	assertContains(t, out, "// unsupported expression (not translated): $inputs.user.name")
}

func TestGenerateInputNamedAsJSONDoesNotCollideWithHelper(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "asJson", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				// The pointer sub-access forces the asJson helper into the
				// script, in the same scope as the input constants.
				Payload: map[string]any{"v": "$inputs.asJson#/k"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "function asJson(v)")
	assertContains(t, out, `const asJson_2 = __ENV["asJson"]`)
	assertContains(t, out, `asJson(asJson_2)["k"]`)
	assertNotContains(t, out, "const asJson =")
}

func TestGeneratePointerRefsNavigateParsedValues(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Steps: []model.Step{
			{StepID: "list", OperationID: "listProducts",
				Outputs: []model.OutputEntry{{Name: "pets", Expression: "$response.body#/items"}}},
			{StepID: "get", OperationID: "getProduct",
				Parameters: []model.Parameter{{Name: "id", In: "path", Value: "$steps.list.outputs.pets#/0/id"}}},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	// The captured const is already parsed JSON: navigate it in JS.
	assertContains(t, out, `${encodeURIComponent(list_pets["0"]["id"])}`)
	assertNotContains(t, out, "unsupported expression")
}

func TestGenerateSubAccessedInputUsesAsJson(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "opts", Type: "object", Default: map[string]any{"lang": "en"}},
			{Name: "plain", Type: "string"},
		},
		Steps: []model.Step{{
			StepID: "list", OperationID: "listProducts",
			Parameters: []model.Parameter{
				{Name: "Accept-Language", In: "header", Value: "$inputs.opts#/lang"},
				// The same input used whole keeps its raw string value.
				{Name: "X-Raw", In: "header", Value: "$inputs.opts"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	// Parsing happens per reference through the helper, so declarations
	// stay plain and whole-value uses are untouched.
	assertContains(t, out, `function asJson(v) { return typeof v === "string" ? JSON.parse(v) : v; }`)
	assertContains(t, out, `const opts = __ENV["opts"] ?? {"lang":"en"};`)
	assertContains(t, out, `asJson(opts)["lang"]`)
	assertContains(t, out, `"X-Raw": opts`)
}

func TestGenerateNoAsJsonHelperWithoutSubAccess(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "plain", Type: "string"}},
		Steps:      []model.Step{{StepID: "list", OperationID: "listProducts"}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertNotContains(t, out, "asJson")
}

func TestGenerateEmbeddedRefInsideDollarLeadingLiteralEmitsHelper(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "coupon", Type: "string"}},
		Steps: []model.Step{{
			StepID:      "create",
			OperationID: "createOrder",
			RequestBody: &model.RequestBody{
				ContentType: "application/json",
				// A '$'-leading literal used to hide the embedded sub-access
				// from the pre-scan, so asJson was interpolated but never
				// declared (ReferenceError at k6 runtime).
				Payload: map[string]any{"note": "$10 off with {$inputs.coupon#/code}"},
			},
		}},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "function asJson(v)")
	assertContains(t, out, `${asJson(coupon)["code"]}`)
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, "// unresolved component reference (parameter dropped): $components.parameters.ghost")
	// The dropped entry's value is never serialised, so it must not be
	// flagged as an unsupported expression.
	assertNotContains(t, out, "// unsupported expression")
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
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertNotContains(t, out, "parameters are not forwarded")
}

func TestGenerateTurnsSelfRetryIntoPollingLoop(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	tests := []struct {
		name    string
		crits   []model.SuccessCriterion
		actions []model.FailureAction
		want    []string
		absent  []string
	}{
		{
			name:    "polls until the checks pass",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "notDone", Type: "retry", RetryAfter: 2, RetryLimit: 15, RetryLimitSet: true}},
			want: []string{
				"import { check, sleep } from 'k6';",
				"  const listChecks = {\n    \"list: $statusCode == 200\": (r) => r.status === 200,\n  };\n  let listRes;\n  for (let attempt = 0; ; attempt++) {\n    listRes = http.request('GET', `${BASE_URL}/products`",
				"    if (attempt === 15 || Object.values(listChecks).every((f) => f(listRes))) break;\n    sleep(2);\n  }\n  if (!check(listRes, listChecks)) return;\n",
			},
			absent: []string{"const listRes", "approximated"},
		},
		{
			name:    "default limit is one retry and no wait",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "once", Type: "retry", StepID: "list"}},
			want:    []string{"attempt === 1 ||", "sleep(0);"},
		},
		{
			name:  "translatable retry criteria stop the loop",
			crits: ok200,
			actions: []model.FailureAction{{Name: "transient", Type: "retry", RetryAfter: 0.5, RetryLimit: 2, RetryLimitSet: true,
				Criteria: []model.SuccessCriterion{{Condition: "$response.body#/state == 'RUNNING'"}}}},
			want:   []string{`|| !((r) => sameText(bodyAt(r, "state"), "RUNNING"))(listRes)) break;`, "sleep(0.5);", "function sameText("},
			absent: []string{"approximated"},
		},
		{
			name:  "untranslatable retry criteria are approximated",
			crits: ok200,
			actions: []model.FailureAction{{Name: "x", Type: "retry",
				Criteria: []model.SuccessCriterion{{Condition: "$statusCode == 503 || $statusCode == 502"}}}},
			want: []string{"  // retry approximated: retries on any failed check, Arazzo only when $statusCode == 503 || $statusCode == 502\n"},
		},
		{
			name:    "nothing checked means nothing to retry on",
			crits:   []model.SuccessCriterion{{Condition: "$statusCode == 200 || $statusCode == 201"}},
			actions: []model.FailureAction{{Name: "poll", Type: "retry"}},
			want:    []string{`// not retried: onFailure "poll", no success criterion is checked`, "const listRes = http.request(", "import { check } from 'k6';"},
			absent:  []string{"for (let attempt"},
		},
		{
			name:    "explicit zero limit",
			crits:   ok200,
			actions: []model.FailureAction{{Name: "never", Type: "retry", RetryLimit: 0, RetryLimitSet: true}},
			want:    []string{"const listRes = http.request("},
			absent:  []string{"for (let attempt", "not retried", "sleep"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: tt.crits, OnFailure: tt.actions}}}
			out := gen(t, wf, shopSources(t), defaultOpts())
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
	wf := model.Workflow{WorkflowID: "wf",
		Inputs: []model.InputProperty{{Name: "BASE_URL_health", Type: "string"}},
		Steps: []model.Step{
			{StepID: "list", OperationID: "$sourceDescriptions.shop-api.listProducts"},
			{StepID: "ping", OperationID: "$sourceDescriptions.health.ping"},
			{StepID: "lost", OperationID: "$sourceDescriptions.health.nope"},
		}}
	out := gen(t, wf, sources, defaultOpts())
	assertContains(t, out, "// Base URLs, one per OpenAPI source: override each with `k6 run -e <name>=<endpoint> <file>`.\n"+
		"//   - BASE_URL_shop_api (source shop-api), default (OpenAPI servers): https://api.shop.test\n"+
		"//   - BASE_URL_health (source health)\n")
	assertContains(t, out, "const BASE_URL_shop_api = __ENV.BASE_URL_shop_api || \"https://api.shop.test\";\nconst BASE_URL_health = __ENV.BASE_URL_health || \"\";\n")
	assertContains(t, out, "http.request('GET', `${BASE_URL_shop_api}/products`")
	assertContains(t, out, "http.request('GET', `${BASE_URL_health}/ping`")
	assertContains(t, out, "`${BASE_URL_health}/__unresolved__/$sourceDescriptions.health.nope`")
	assertContains(t, out, "const BASE_URL_health_2 = __ENV[\"BASE_URL_health\"]")
	assertNotContains(t, out, "${BASE_URL}")

	sources["shop_api"] = loadSource(t, noServerSpec)
	wf.Steps[1].OperationID = "$sourceDescriptions.shop_api.ping"
	if _, err := Generate(wf, sources, defaultOpts()); err == nil || !strings.Contains(err.Error(), "BASE_URL_shop_api") {
		t.Fatalf("want a collision error naming BASE_URL_shop_api, got %v", err)
	}
}

const securedSpec = `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
security: [ { bearerAuth: [] } ]
paths:
  /orders:
    get: { operationId: listOrders, responses: { "200": { description: ok } } }
components:
  securitySchemes:
    bearerAuth: { type: http, scheme: bearer }
`

func TestGenerateSendsCredentialsFromSecuritySchemes(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listOrders"}}}
	out := gen(t, wf, map[string]*oasresolver.Source{"api": loadSource(t, securedSpec)}, defaultOpts())
	assertContains(t, out, `const bearerAuth = __ENV["bearerAuth"]`)
	assertContains(t, out, "  // credential: Authorization from security scheme bearerAuth (http bearer), input bearerAuth\n")
	assertContains(t, out, "\"Authorization\": `Bearer ${bearerAuth}`")
}

// assertValidJS runs the generated script through `node --check` (syntax
// only) when node is installed, so hostile names are proven not to break
// the script rather than merely matched against expected text.
func assertValidJS(t *testing.T, script string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("node not installed, JS syntax check skipped")
		return
	}
	path := filepath.Join(t.TempDir(), "script.mjs")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
		t.Fatalf("generated script is not valid JS: %v\n%s\n--- script ---\n%s", err, out, script)
	}
}

func TestGenerateAvoidsJSReservedAndColliding(t *testing.T) {
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs: []model.InputProperty{
			{Name: "default", Type: "string"},
			{Name: "attempt", Type: "string"},
			{Name: "sleep", Type: "string"},
		},
		Steps: []model.Step{
			{StepID: "step-1", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
				OnFailure:  []model.FailureAction{{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}},
				Parameters: []model.Parameter{{Name: "X-Default", In: "header", Value: "$inputs.default"}}},
			{StepID: "step_1", OperationID: "listProducts", SuccessCriteria: []model.SuccessCriterion{{Condition: "$statusCode == 200"}},
				OnFailure: []model.FailureAction{{Name: "poll", Type: "retry", RetryLimit: 2, RetryLimitSet: true}}},
		},
	}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `const default_2 = __ENV["default"]`)
	assertContains(t, out, `const attempt_2 = __ENV["attempt"]`)
	assertContains(t, out, `const sleep_2 = __ENV["sleep"]`)
	assertContains(t, out, `"X-Default": default_2`)
	assertContains(t, out, "let step_1Res;")
	assertContains(t, out, "let step_1Res_2;")
	assertContains(t, out, "const step_1Checks = {")
	assertContains(t, out, "const step_1Checks_2 = {")
	assertValidJS(t, out)
}

func TestGenerateKeepsEveryCheckWhenLabelsRepeat(t *testing.T) {
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{
		StepID: "s", OperationID: "listProducts",
		SuccessCriteria: []model.SuccessCriterion{
			{Condition: "^ok$", Context: "$response.header.X-A", Type: "regex"},
			{Condition: "^ok$", Context: "$response.header.X-B", Type: "regex"},
			{Condition: "$statusCode == 200"},
			{Condition: "$statusCode == 200"},
		},
	}}}
	out := gen(t, wf, shopSources(t), defaultOpts())
	assertContains(t, out, `"s: ^ok$ ($response.header.X-A)": (r) => matchesRe(headerOf(r, "X-A"), "^ok$"),`)
	assertContains(t, out, `"s: ^ok$ ($response.header.X-B)": (r) => matchesRe(headerOf(r, "X-B"), "^ok$"),`)
	assertContains(t, out, `"s: $statusCode == 200": (r) => r.status === 200,`)
	assertContains(t, out, `"s: $statusCode == 200 #2": (r) => r.status === 200,`)
	assertValidJS(t, out)
}
