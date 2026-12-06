package oasresolver

import (
	"reflect"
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
		"basic":  {"credential: Authorization from security scheme basicAuth (http basic), input basicAuth holds base64(user:password)"},
		"oauth":  {"credential: Authorization from security scheme oauth (oauth2), input oauth holds an access token; obtaining it is not generated"},
		"digest": {"credential not sent: security scheme digestAuth (http digest) is not supported"},
		"mtls":   {"credential not sent: security scheme mtls (mutualTLS) is not supported"},
		"ghost":  {"credential not sent: security scheme ghost (undeclared in components.securitySchemes) is not supported"},
		"odd":    {`credential not sent: security scheme "odd-name" is not a valid variable name`},
	}
	for _, s := range got.Steps {
		if !reflect.DeepEqual(s.Notes, wantNotes[s.StepID]) {
			t.Errorf("step %s notes = %#v; want %#v", s.StepID, s.Notes, wantNotes[s.StepID])
		}
	}
}
