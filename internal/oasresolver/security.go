package oasresolver

import (
	"fmt"
	"maps"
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

// Security returns the credentials the operation requires, from the
// operation or else the document: the first security requirement whose
// schemes can all be sent, else the first one (so the unsupported scheme
// is named). An explicit empty `security: []` or an optional `{}`
// alternative means no credential is required.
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
	alternatives := make([][]Credential, len(reqs))
	for i, r := range reqs {
		for name := range r.Requirements.KeysFromOldest() {
			c := Credential{Scheme: name}
			if s.doc.Components != nil && s.doc.Components.SecuritySchemes != nil {
				if def, ok := s.doc.Components.SecuritySchemes.Get(name); ok && def != nil {
					c.Type, c.HTTPScheme, c.In, c.Param = def.Type, strings.ToLower(def.Scheme), def.In, def.Name
				}
			}
			alternatives[i] = append(alternatives[i], c)
		}
	}
	for _, alt := range alternatives {
		if allSendable(alt) {
			return alt
		}
	}
	return alternatives[0]
}

func allSendable(creds []Credential) bool {
	for _, c := range creds {
		if _, _, ok := credentialParam(c, c.Scheme); !ok {
			return false
		}
	}
	return true
}

var credentialInputRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

var nonWordRe = regexp.MustCompile(`[^A-Za-z0-9_]`)

// WithCredentials returns the workflow with, on each HTTP step whose
// operation requires a credential the step does not already send, the
// parameter carrying it. Its value reads a workflow input named after the
// security scheme (prefixed with the source name, and numbered if needed,
// when another source already uses that scheme name), declared when the
// workflow has none of that name, so both generators document and
// translate it like any other input. The step's Notes explain what was
// added, which declared input is reused, or why a scheme could not be
// sent.
func WithCredentials(wf model.Workflow, sources map[string]*Source) model.Workflow {
	declared := map[string]bool{}
	for _, in := range wf.Inputs {
		declared[in.Name] = true
	}
	userDeclared := maps.Clone(declared)
	owner := map[string]credentialOwner{}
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
			key := credentialOwner{name, c.Scheme}
			input := credentialInput(key, owner)
			p, note, ok := credentialParam(c, input)
			if ok && hasParam(s.Parameters, p) {
				continue
			}
			s.Notes = append(s.Notes[:len(s.Notes):len(s.Notes)], note)
			if !ok {
				continue
			}
			owner[input] = key
			s.Parameters = append(s.Parameters[:len(s.Parameters):len(s.Parameters)], p)
			if userDeclared[input] {
				s.Notes = append(s.Notes, fmt.Sprintf("credential: input %s is declared by the workflow and reused for security scheme %s", input, c.Scheme))
			}
			if !declared[input] {
				declared[input] = true
				inputs = append(inputs, model.InputProperty{Name: input, Type: "string", Required: true})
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

type credentialOwner struct{ source, scheme string }

// credentialInput names the input carrying key's credential: the scheme
// name for the first source using it, else the scheme prefixed with the
// source name, made a valid variable name and suffixed until no other
// (source, scheme) pair owns it. A workflow input of that name is reused.
func credentialInput(key credentialOwner, owner map[string]credentialOwner) string {
	if o, taken := owner[key.scheme]; !taken || o == key {
		return key.scheme
	}
	base := nonWordRe.ReplaceAllString(key.source, "_") + "_" + key.scheme
	if base[0] >= '0' && base[0] <= '9' {
		base = "_" + base
	}
	input := base
	for n := 2; ; n++ {
		if o, taken := owner[input]; !taken || o == key {
			return input
		}
		input = fmt.Sprintf("%s_%d", base, n)
	}
}

// credentialParam maps a credential to the parameter that sends it, with
// the comment describing it; ok=false when the scheme cannot be wired,
// the comment then saying why.
func credentialParam(c Credential, inputName string) (p model.Parameter, note string, ok bool) {
	if !credentialInputRe.MatchString(inputName) {
		return p, fmt.Sprintf("credential not sent: security scheme %q does not make a valid variable name", c.Scheme), false
	}
	input := "$inputs." + inputName
	header := func(prefix string) model.Parameter {
		return model.Parameter{Name: "Authorization", In: "header", Value: prefix + " {" + input + "}"}
	}
	switch {
	case c.Type == "http" && c.HTTPScheme == "bearer":
		return header("Bearer"), fmt.Sprintf("credential: Authorization from security scheme %s (http bearer), input %s", c.Scheme, inputName), true
	case c.Type == "http" && c.HTTPScheme == "basic":
		return header("Basic"), fmt.Sprintf("credential: Authorization from security scheme %s (http basic), input %s holds base64(user:password)", c.Scheme, inputName), true
	case c.Type == "oauth2" || c.Type == "openIdConnect":
		return header("Bearer"), fmt.Sprintf("credential: Authorization from security scheme %s (%s), input %s holds an access token; obtaining it is not generated", c.Scheme, c.Type, inputName), true
	case c.Type == "apiKey" && c.Param != "" && (c.In == "header" || c.In == "query" || c.In == "cookie"):
		return model.Parameter{Name: c.Param, In: c.In, Value: input}, fmt.Sprintf("credential: %s %s from security scheme %s (apiKey), input %s", c.In, c.Param, c.Scheme, inputName), true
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
