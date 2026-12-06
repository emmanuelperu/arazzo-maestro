package oasresolver

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// Credential is one security scheme an operation requires.
type Credential struct {
	Scheme     string // the securitySchemes key
	Type       string // apiKey, http, oauth2, openIdConnect or mutualTLS
	HTTPScheme string // lower-cased `scheme` of an http credential (bearer, basic, ...)
	In         string // header, query or cookie, for apiKey
	Param      string // parameter name, for apiKey
}

// Security returns the credentials the operation requires: its first
// security requirement, from the operation or else the document. An
// explicit empty `security: []` or an optional `{}` alternative means
// no credential is required.
func (s *Source) Security(op Operation) []Credential {
	reqs := s.doc.Security
	if op.Spec != nil && op.Spec.Security != nil {
		reqs = op.Spec.Security
	}
	if len(reqs) == 0 {
		return nil
	}
	for _, r := range reqs {
		if r == nil || r.ContainsEmptyRequirement || r.Requirements == nil || r.Requirements.Len() == 0 {
			return nil
		}
	}
	var out []Credential
	for name := range reqs[0].Requirements.KeysFromOldest() {
		c := Credential{Scheme: name}
		if s.doc.Components != nil && s.doc.Components.SecuritySchemes != nil {
			if def, ok := s.doc.Components.SecuritySchemes.Get(name); ok && def != nil {
				c.Type, c.HTTPScheme, c.In, c.Param = def.Type, strings.ToLower(def.Scheme), def.In, def.Name
			}
		}
		out = append(out, c)
	}
	return out
}

var credentialInputRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// WithCredentials returns the workflow with, on each HTTP step whose
// operation requires a credential the step does not already send, the
// parameter carrying it. Its value reads the workflow input named after
// the security scheme, declared when the workflow has none of that name,
// so both generators document and translate it like any other input.
// The step's Notes explain what was added or why a scheme could not be.
func WithCredentials(wf model.Workflow, sources map[string]*Source) model.Workflow {
	declared := map[string]bool{}
	for _, in := range wf.Inputs {
		declared[in.Name] = true
	}
	steps := make([]model.Step, len(wf.Steps))
	copy(steps, wf.Steps)
	var inputs []model.InputProperty
	for i, s := range steps {
		if s.WorkflowID != "" || s.IsAsync() {
			continue
		}
		op, ok := ResolveStepOperation(s, sources)
		if !ok {
			continue
		}
		name, _ := StepSource(s, sources)
		for _, c := range sources[name].Security(op) {
			p, note, ok := credentialParam(c)
			if ok && hasParam(s.Parameters, p) {
				continue
			}
			s.Notes = append(s.Notes[:len(s.Notes):len(s.Notes)], note)
			if !ok {
				continue
			}
			s.Parameters = append(s.Parameters[:len(s.Parameters):len(s.Parameters)], p)
			if !declared[c.Scheme] {
				declared[c.Scheme] = true
				inputs = append(inputs, model.InputProperty{Name: c.Scheme, Type: "string", Required: true})
			}
		}
		steps[i] = s
	}
	wf.Steps = steps
	if len(inputs) > 0 {
		wf.Inputs = append(wf.Inputs[:len(wf.Inputs):len(wf.Inputs)], inputs...)
	}
	return wf
}

// credentialParam maps a credential to the parameter that sends it, with
// the comment describing it; ok=false when the scheme cannot be wired,
// the comment then saying why.
func credentialParam(c Credential) (p model.Parameter, note string, ok bool) {
	if !credentialInputRe.MatchString(c.Scheme) {
		return p, fmt.Sprintf("credential not sent: security scheme %q is not a valid variable name", c.Scheme), false
	}
	input := "$inputs." + c.Scheme
	header := func(prefix string) model.Parameter {
		return model.Parameter{Name: "Authorization", In: "header", Value: prefix + " {" + input + "}"}
	}
	switch {
	case c.Type == "http" && c.HTTPScheme == "bearer":
		return header("Bearer"), fmt.Sprintf("credential: Authorization from security scheme %s (http bearer), input %s", c.Scheme, c.Scheme), true
	case c.Type == "http" && c.HTTPScheme == "basic":
		return header("Basic"), fmt.Sprintf("credential: Authorization from security scheme %s (http basic), input %s holds base64(user:password)", c.Scheme, c.Scheme), true
	case c.Type == "oauth2" || c.Type == "openIdConnect":
		return header("Bearer"), fmt.Sprintf("credential: Authorization from security scheme %s (%s), input %s holds an access token; obtaining it is not generated", c.Scheme, c.Type, c.Scheme), true
	case c.Type == "apiKey" && c.Param != "" && (c.In == "header" || c.In == "query" || c.In == "cookie"):
		return model.Parameter{Name: c.Param, In: c.In, Value: input}, fmt.Sprintf("credential: %s %s from security scheme %s (apiKey), input %s", c.In, c.Param, c.Scheme, c.Scheme), true
	}
	kind := strings.TrimSpace(c.Type + " " + c.HTTPScheme)
	if kind == "" {
		kind = "undeclared in components.securitySchemes"
	}
	return p, fmt.Sprintf("credential not sent: security scheme %s (%s) is not supported", c.Scheme, kind), false
}

// hasParam reports whether the step already sends p's parameter (header
// names compare case-insensitively), so an explicit value always wins.
func hasParam(params []model.Parameter, p model.Parameter) bool {
	for _, q := range params {
		if q.In == p.In && (q.Name == p.Name || (p.In == "header" && strings.EqualFold(q.Name, p.Name))) {
			return true
		}
	}
	return false
}
