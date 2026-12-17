package oasresolver

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

const securitySpec = `
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
security:
  - bearerAuth: []
paths:
  /default:
    get: { operationId: inherits, responses: { "200": { description: ok } } }
  /public:
    get: { operationId: public, security: [], responses: { "200": { description: ok } } }
  /optional:
    get: { operationId: optional, security: [ { apiKeyHeader: [] }, {} ], responses: { "200": { description: ok } } }
  /both:
    get: { operationId: both, security: [ { apiKeyQuery: [], apiKeyCookie: [] }, { basicAuth: [] } ], responses: { "200": { description: ok } } }
  /basic:
    get: { operationId: basic, security: [ { basicAuth: [] } ], responses: { "200": { description: ok } } }
  /oauth:
    get: { operationId: oauth, security: [ { oauth: [read] } ], responses: { "200": { description: ok } } }
  /digest:
    get: { operationId: digest, security: [ { digestAuth: [] } ], responses: { "200": { description: ok } } }
  /mtls:
    get: { operationId: mtls, security: [ { mtls: [] } ], responses: { "200": { description: ok } } }
  /ghost:
    get: { operationId: ghost, security: [ { ghost: [] } ], responses: { "200": { description: ok } } }
  /odd:
    get: { operationId: odd, security: [ { odd-name: [] } ], responses: { "200": { description: ok } } }
  /fallback:
    get: { operationId: fallback, security: [ { mtls: [] }, { bearerAuth: [] } ], responses: { "200": { description: ok } } }
components:
  securitySchemes:
    bearerAuth: { type: http, scheme: Bearer }
    basicAuth: { type: http, scheme: basic }
    digestAuth: { type: http, scheme: digest }
    apiKeyHeader: { type: apiKey, in: header, name: X-Api-Key }
    apiKeyQuery: { type: apiKey, in: query, name: api_key }
    apiKeyCookie: { type: apiKey, in: cookie, name: session }
    oauth: { type: oauth2, flows: { clientCredentials: { tokenUrl: https://auth.example.com/token, scopes: { read: read } } } }
    mtls: { type: mutualTLS }
    odd-name: { type: http, scheme: bearer }
`

func TestSecurity(t *testing.T) {
	src, err := Load(writeSpec(t, securitySpec))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		opID string
		want []Credential
	}{
		{"inherits", []Credential{{Scheme: "bearerAuth", Type: "http", HTTPScheme: "bearer"}}},
		{"public", nil},
		{"optional", nil},
		{"both", []Credential{
			{Scheme: "apiKeyQuery", Type: "apiKey", In: "query", Param: "api_key"},
			{Scheme: "apiKeyCookie", Type: "apiKey", In: "cookie", Param: "session"},
		}},
		{"ghost", []Credential{{Scheme: "ghost"}}},
		// mutualTLS cannot be sent, so the bearer alternative is used.
		{"fallback", []Credential{{Scheme: "bearerAuth", Type: "http", HTTPScheme: "bearer"}}},
	}
	for _, tt := range tests {
		t.Run(tt.opID, func(t *testing.T) {
			op, err := src.Resolve(tt.opID)
			if err != nil {
				t.Fatal(err)
			}
			if got := src.Security(op); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Security(%s) = %+v; want %+v", tt.opID, got, tt.want)
			}
		})
	}
}

func TestWithCredentials(t *testing.T) {
	src, err := Load(writeSpec(t, securitySpec))
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]*Source{"api": src}
	wf := model.Workflow{
		WorkflowID: "wf",
		Inputs:     []model.InputProperty{{Name: "basicAuth", Type: "string"}},
		Steps: []model.Step{
			{StepID: "inherits", OperationID: "inherits"},
			{StepID: "explicit", OperationID: "inherits", Parameters: []model.Parameter{{Name: "authorization", In: "header", Value: "Bearer abc"}}},
			{StepID: "public", OperationID: "public"},
			{StepID: "both", OperationID: "both"},
			{StepID: "basic", OperationID: "basic"},
			{StepID: "oauth", OperationID: "oauth"},
			{StepID: "digest", OperationID: "digest"},
			{StepID: "mtls", OperationID: "mtls"},
			{StepID: "ghost", OperationID: "ghost"},
			{StepID: "odd", OperationID: "odd"},
			{StepID: "nested", WorkflowID: "other"},
		},
	}
	got := WithCredentials(wf, sources)

	wantParams := map[string][]model.Parameter{
		"inherits": {{Name: "Authorization", In: "header", Value: "Bearer {$inputs.bearerAuth}"}},
		"explicit": {{Name: "authorization", In: "header", Value: "Bearer abc"}},
		"both":     {{Name: "api_key", In: "query", Value: "$inputs.apiKeyQuery"}, {Name: "session", In: "cookie", Value: "$inputs.apiKeyCookie"}},
		"basic":    {{Name: "Authorization", In: "header", Value: "Basic {$inputs.basicAuth}"}},
		"oauth":    {{Name: "Authorization", In: "header", Value: "Bearer {$inputs.oauth}"}},
	}
	for _, s := range got.Steps {
		if !reflect.DeepEqual(s.Parameters, wantParams[s.StepID]) {
			t.Errorf("step %s parameters = %+v; want %+v", s.StepID, s.Parameters, wantParams[s.StepID])
		}
	}
	if len(wf.Steps[0].Parameters) != 0 {
		t.Error("the input workflow was mutated")
	}

	// basicAuth already is an input: reused, not redeclared.
	wantInputs := []model.InputProperty{
		{Name: "basicAuth", Type: "string"},
		{Name: "bearerAuth", Type: "string", Required: true},
		{Name: "apiKeyQuery", Type: "string", Required: true},
		{Name: "apiKeyCookie", Type: "string", Required: true},
		{Name: "oauth", Type: "string", Required: true},
	}
	if !reflect.DeepEqual(got.Inputs, wantInputs) {
		t.Errorf("inputs = %+v; want %+v", got.Inputs, wantInputs)
	}

	wantNotes := map[string][]string{
		"inherits": {"credential: Authorization from security scheme bearerAuth (http bearer), input bearerAuth"},
		"both": {
			"credential: query api_key from security scheme apiKeyQuery (apiKey), input apiKeyQuery",
			"credential: cookie session from security scheme apiKeyCookie (apiKey), input apiKeyCookie",
		},
		"basic": {
			"credential: Authorization from security scheme basicAuth (http basic), input basicAuth holds base64(user:password)",
			"credential: input basicAuth is declared by the workflow and reused for security scheme basicAuth",
		},
		"oauth":  {"credential: Authorization from security scheme oauth (oauth2), input oauth holds an access token; obtaining it is not generated"},
		"digest": {"credential not sent: security scheme digestAuth (http digest) is not supported"},
		"mtls":   {"credential not sent: security scheme mtls (mutualTLS) is not supported"},
		"ghost":  {"credential not sent: security scheme ghost (undeclared in components.securitySchemes) is not supported"},
		"odd":    {`credential not sent: security scheme "odd-name" does not make a valid variable name`},
	}
	for _, s := range got.Steps {
		if !reflect.DeepEqual(s.Notes, wantNotes[s.StepID]) {
			t.Errorf("step %s notes = %#v; want %#v", s.StepID, s.Notes, wantNotes[s.StepID])
		}
	}
}

func TestWithCredentialsKeepsSourcesApart(t *testing.T) {
	spec := `
openapi: "3.1.0"
info: { title: Other, version: "1.0.0" }
security: [ { bearerAuth: [] } ]
paths:
  /things:
    get: { operationId: listThings, responses: { "200": { description: ok } } }
components:
  securitySchemes:
    bearerAuth: { type: http, scheme: bearer }
`
	first, err := Load(writeSpec(t, securitySpec))
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(writeSpec(t, spec))
	if err != nil {
		t.Fatal(err)
	}
	wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{
		{StepID: "a", OperationID: "$sourceDescriptions.shop-api.inherits"},
		{StepID: "b", OperationID: "$sourceDescriptions.other-api.listThings"},
	}}
	got := WithCredentials(wf, map[string]*Source{"shop-api": first, "other-api": second})
	if v := got.Steps[0].Parameters[0].Value; v != "Bearer {$inputs.bearerAuth}" {
		t.Errorf("first source keeps the scheme name, got %v", v)
	}
	if v := got.Steps[1].Parameters[0].Value; v != "Bearer {$inputs.other_api_bearerAuth}" {
		t.Errorf("second source gets its own input, got %v", v)
	}
	if len(got.Inputs) != 2 || got.Inputs[1].Name != "other_api_bearerAuth" {
		t.Errorf("inputs = %+v", got.Inputs)
	}
}

type sourceScheme struct{ source, scheme string }

// bearerSpec is an OpenAPI document whose only operation, ping, requires
// the given http bearer scheme.
func bearerSpec(scheme string) string {
	return fmt.Sprintf(`
openapi: "3.1.0"
info: { title: Secured, version: "1.0.0" }
security: [ { %[1]s: [] } ]
paths:
  /ping:
    get: { operationId: ping, responses: { "200": { description: ok } } }
components:
  securitySchemes:
    %[1]s: { type: http, scheme: bearer }
`, scheme)
}

// credentialWorkflow builds one step per (source, scheme) pair, in order,
// each calling the ping operation of its own source.
func credentialWorkflow(t *testing.T, pairs []sourceScheme) (model.Workflow, map[string]*Source) {
	t.Helper()
	sources := map[string]*Source{}
	wf := model.Workflow{WorkflowID: "wf"}
	for i, p := range pairs {
		src, err := Load(writeSpec(t, bearerSpec(p.scheme)))
		if err != nil {
			t.Fatal(err)
		}
		sources[p.source] = src
		wf.Steps = append(wf.Steps, model.Step{StepID: fmt.Sprintf("step%d", i), OperationID: "$sourceDescriptions." + p.source + ".ping"})
	}
	return wf, sources
}

var bearerInputRe = regexp.MustCompile(`^Bearer \{\$inputs\.([A-Za-z_][A-Za-z0-9_]*)\}$`)

// sentCredentialInput returns the input the step's Authorization header
// reads, failing the test when the credential is not sent from a valid
// input name.
func sentCredentialInput(t *testing.T, s model.Step) string {
	t.Helper()
	for _, n := range s.Notes {
		if strings.HasPrefix(n, "credential not sent:") {
			t.Errorf("step %s: %q", s.StepID, n)
		}
	}
	if len(s.Parameters) != 1 || s.Parameters[0].Name != "Authorization" || s.Parameters[0].In != "header" {
		t.Errorf("step %s parameters = %+v; want one Authorization header", s.StepID, s.Parameters)
		return ""
	}
	v, _ := s.Parameters[0].Value.(string)
	m := bearerInputRe.FindStringSubmatch(v)
	if m == nil {
		t.Errorf("step %s Authorization = %q; want Bearer {$inputs.<valid variable name>}", s.StepID, v)
		return ""
	}
	return m[1]
}

func TestWithCredentialsGivesEachSourceSchemeItsOwnValidInput(t *testing.T) {
	tests := []struct {
		name  string
		pairs []sourceScheme
		plain map[int]string // step index -> input expected to keep the plain scheme name
	}{
		{
			name:  "source names starting with a digit",
			pairs: []sourceScheme{{"1api", "bearerAuth"}, {"2api", "bearerAuth"}},
			plain: map[int]string{0: "bearerAuth"},
		},
		{
			name: "prefixed name already owned by another source",
			pairs: []sourceScheme{
				{"s0", "bearerAuth"}, {"a_b", "bearerAuth"}, {"s1", "b_bearerAuth"}, {"a", "b_bearerAuth"},
			},
			plain: map[int]string{0: "bearerAuth", 2: "b_bearerAuth"},
		},
		{
			name:  "source names that sanitise alike",
			pairs: []sourceScheme{{"api", "bearerAuth"}, {"1-api", "bearerAuth"}, {"1_api", "bearerAuth"}},
			plain: map[int]string{0: "bearerAuth"},
		},
		{
			name:  "digit prefix meeting an underscore source",
			pairs: []sourceScheme{{"api", "bearerAuth"}, {"1api", "bearerAuth"}, {"_1api", "bearerAuth"}, {"x_1api", "bearerAuth"}},
			plain: map[int]string{0: "bearerAuth"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wf, sources := credentialWorkflow(t, tt.pairs)
			got := WithCredentials(wf, sources)

			owner := map[string]string{}
			for i, s := range got.Steps {
				input := sentCredentialInput(t, s)
				if input == "" {
					continue
				}
				if want, ok := tt.plain[i]; ok && input != want {
					t.Errorf("step %s (source %s) input = %s; want the plain scheme name %s", s.StepID, tt.pairs[i].source, input, want)
				}
				if o, taken := owner[input]; taken {
					t.Errorf("sources %s and %s share the credential input %s", o, tt.pairs[i].source, input)
				}
				owner[input] = tt.pairs[i].source
			}
			if len(owner) != len(tt.pairs) {
				t.Errorf("got %d distinct credential inputs; want %d", len(owner), len(tt.pairs))
			}
		})
	}
}

func TestWithCredentialsDeclaresRenamedInputsAsRequired(t *testing.T) {
	pairs := []sourceScheme{{"s0", "bearerAuth"}, {"a_b", "bearerAuth"}, {"s1", "b_bearerAuth"}, {"a", "b_bearerAuth"}, {"2api", "bearerAuth"}}
	wf, sources := credentialWorkflow(t, pairs)
	got := WithCredentials(wf, sources)

	declared := map[string]model.InputProperty{}
	for _, in := range got.Inputs {
		if _, dup := declared[in.Name]; dup {
			t.Errorf("input %s declared twice", in.Name)
		}
		declared[in.Name] = in
	}
	if len(got.Inputs) != len(pairs) {
		t.Errorf("inputs = %+v; want one per (source, scheme) pair", got.Inputs)
	}
	for _, s := range got.Steps {
		input := sentCredentialInput(t, s)
		if input == "" {
			continue
		}
		want := model.InputProperty{Name: input, Type: "string", Required: true}
		if in := declared[input]; !reflect.DeepEqual(in, want) {
			t.Errorf("step %s reads input %s, declared as %+v; want %+v", s.StepID, input, in, want)
		}
	}
}

func TestWithCredentialsReusesDeclaredSchemeInputAcrossSources(t *testing.T) {
	wf, sources := credentialWorkflow(t, []sourceScheme{{"s0", "bearerAuth"}, {"1api", "bearerAuth"}})
	wf.Inputs = []model.InputProperty{{Name: "bearerAuth", Type: "string"}}
	got := WithCredentials(wf, sources)

	first := sentCredentialInput(t, got.Steps[0])
	if first != "bearerAuth" {
		t.Errorf("first source input = %s; want the declared bearerAuth", first)
	}
	reuse := "credential: input bearerAuth is declared by the workflow and reused for security scheme bearerAuth"
	if !slices.Contains(got.Steps[0].Notes, reuse) {
		t.Errorf("first step notes = %#v; want %q", got.Steps[0].Notes, reuse)
	}
	second := sentCredentialInput(t, got.Steps[1])
	if second == "" || second == "bearerAuth" {
		t.Fatalf("second source input = %q; want its own input", second)
	}
	want := []model.InputProperty{
		{Name: "bearerAuth", Type: "string"},
		{Name: second, Type: "string", Required: true},
	}
	if !reflect.DeepEqual(got.Inputs, want) {
		t.Errorf("inputs = %+v; want %+v", got.Inputs, want)
	}
}

func TestWithCredentialsReusesDeclaredInputNamedLikeTheDerivedName(t *testing.T) {
	wf, sources := credentialWorkflow(t, []sourceScheme{{"api", "bearerAuth"}, {"other_api", "bearerAuth"}})
	wf.Inputs = []model.InputProperty{{Name: "other_api_bearerAuth", Type: "string"}}
	got := WithCredentials(wf, sources)

	if first := sentCredentialInput(t, got.Steps[0]); first != "bearerAuth" {
		t.Errorf("first source input = %s; want bearerAuth", first)
	}
	if second := sentCredentialInput(t, got.Steps[1]); second != "other_api_bearerAuth" {
		t.Errorf("second source input = %s; want the declared other_api_bearerAuth", second)
	}
	reuse := "credential: input other_api_bearerAuth is declared by the workflow and reused for security scheme bearerAuth"
	if !slices.Contains(got.Steps[1].Notes, reuse) {
		t.Errorf("second step notes = %#v; want %q", got.Steps[1].Notes, reuse)
	}
	want := []model.InputProperty{
		{Name: "other_api_bearerAuth", Type: "string"},
		{Name: "bearerAuth", Type: "string", Required: true},
	}
	if !reflect.DeepEqual(got.Inputs, want) {
		t.Errorf("inputs = %+v; want %+v", got.Inputs, want)
	}
}
