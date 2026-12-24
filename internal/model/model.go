// Package model defines the typed representation of the subset of Arazzo
// the visualiser actually renders. Unknown YAML fields are ignored, the
// validator is supposed to run upstream.
package model

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// InputProperty is a single property listed under a workflow's `inputs`
// block. Nested object properties are flattened to dotted names
// ("user.name") for declaration purposes; arrays, enums and $ref stay
// out of the model (the schema pass validates them).
type InputProperty struct {
	Name     string
	Type     string
	Default  any
	Required bool
}

// Parameter is one entry of a step's `parameters` array. Reference is
// set when the entry was declared as a Reusable Object
// (`{reference: $components.parameters.<name>}`); the other fields then
// hold the resolved component (inlined at parse time), or stay zero
// when the reference does not resolve (the linter reports it).
// Inherited marks a copy merged in from the workflow-level `parameters`
// defaults, which apply to every step unless overridden. Component
// names the components.parameters entry a resolved reference inlined.
type Parameter struct {
	Name      string
	In        string
	Value     any
	Reference string
	Inherited bool
	Component string
}

// RequestBody mirrors the optional `requestBody` block of a step.
type RequestBody struct {
	ContentType  string
	Payload      any
	Replacements []Replacement
}

// Replacement is one entry of a request body's `replacements` array (a
// Payload Replacement Object): the value at the `target` JSON pointer is
// set to `Value` before the body is sent. Both fields are required.
type Replacement struct {
	Target             string
	TargetSelectorType string // Arazzo 1.1: jsonpath, xpath or jsonpointer; empty means the content type's default
	Value              any
}

// SuccessCriterion is one assertion checked after a step. Type is one
// of the spec's simple/regex/jsonpath/xpath (empty means simple);
// TypeVersion carries the Criterion Expression Type Object version
// (written flat next to `type` per the official schema, or nested
// under it per the spec prose). Context is the runtime expression the
// condition is applied to, required by the spec whenever Type is set.
type SuccessCriterion struct {
	Condition   string
	Context     string
	Type        string
	TypeVersion string
}

// Describe returns the criterion for a generated comment: the condition
// prefixed with its declared type and version, followed by its context.
func (c SuccessCriterion) Describe() string {
	out := c.Condition
	if c.Type != "" || c.TypeVersion != "" {
		typ := c.Type
		if c.TypeVersion != "" {
			typ = strings.TrimSpace(typ + " " + c.TypeVersion)
		}
		out = "[" + typ + "] " + out
	}
	if c.Context != "" {
		out += "  (context: " + c.Context + ")"
	}
	return out
}

// IsSimple reports whether the criterion is in the spec's simple
// condition mini-language.
func (c SuccessCriterion) IsSimple() bool {
	return (c.Type == "" && c.TypeVersion == "") || c.Type == "simple"
}

// TypeLabel returns the input's type plus its required marker for
// generated header comments.
func (in InputProperty) TypeLabel() string {
	if in.Required {
		return strings.TrimPrefix(in.Type+", required", ", ")
	}
	return in.Type
}

// Step is one entry of a workflow's `steps` array. OperationID,
// OperationPath, WorkflowID and ChannelPath are mutually exclusive per
// the Arazzo step oneOf; the schema pass reports violations, the model
// just holds whichever was declared.
type Step struct {
	StepID             string
	Description        string
	OperationID        string
	OperationPath      string
	WorkflowID         string
	ChannelPath        string   // AsyncAPI channel reference (Arazzo 1.1)
	Action             string   // "send" or "receive", AsyncAPI steps only
	TargetsAsyncSource bool     // operationId or operationPath targets a source of type asyncapi
	CorrelationID      string   // matches a received message to its request
	Timeout            int      // milliseconds to wait before the step fails, 0 when unset
	DependsOn          []string // steps that must complete first
	Parameters         []Parameter
	RequestBody        *RequestBody
	SuccessCriteria    []SuccessCriterion
	Outputs            []OutputEntry
	OnSuccess          []SuccessAction
	OnFailure          []FailureAction
	Notes              []string // generator comments, never parsed (see oasresolver.WithCredentials)
}

// IsAsync reports whether the step sends or receives a message on an
// AsyncAPI channel instead of calling an HTTP operation.
func (s Step) IsAsync() bool {
	return s.ChannelPath != "" || s.Action != "" || s.TargetsAsyncSource
}

// AsyncKind names an AsyncAPI step for generated comments, e.g.
// "AsyncAPI receive step".
func (s Step) AsyncKind() string {
	if s.Action == "" {
		return "AsyncAPI step"
	}
	return "AsyncAPI " + s.Action + " step"
}

// SelfRetry returns the first onFailure retry that targets the step
// itself (no stepId, or its own) and its effective limit, which the
// spec defaults to one retry when retryLimit is absent. Actions run in
// order and the first match wins, so a retry after an action without
// criteria is unreachable.
func (s Step) SelfRetry() (FailureAction, int, bool) {
	for _, a := range s.OnFailure {
		if a.Type == "retry" && a.WorkflowID == "" && (a.StepID == "" || a.StepID == s.StepID) {
			if a.RetryLimitSet {
				return a, a.RetryLimit, true
			}
			return a, 1, true
		}
		if a.Reference == "" && len(a.Criteria) == 0 {
			break
		}
	}
	return FailureAction{}, 0, false
}

// SuccessAction is one entry of a step's `onSuccess` array. Per the
// Arazzo spec, `Type` is one of "end" or "goto". Reference is set when
// the entry was declared as a Reusable Object; see Parameter.Reference.
type SuccessAction struct {
	Name       string
	Type       string // "end" | "goto"
	StepID     string // when Type == "goto" within the current workflow
	WorkflowID string // when Type == "goto" to a different workflow
	Criteria   []SuccessCriterion
	Parameters []Parameter // Arazzo 1.1: passed to the workflowId target
	Reference  string
	Inherited  bool // merged in from the workflow-level defaults
}

// FailureAction is one entry of a step's `onFailure` array. Per the
// Arazzo spec, `Type` is one of "end", "goto", or "retry". Reference is
// set when the entry was declared as a Reusable Object; see
// Parameter.Reference.
type FailureAction struct {
	Name          string
	Type          string // "end" | "goto" | "retry"
	StepID        string
	WorkflowID    string
	RetryAfter    float64 // seconds (spec: non-negative decimal), only when Type == "retry"
	RetryLimit    int     // count, only when Type == "retry"
	RetryLimitSet bool    // distinguishes an explicit 0 from the spec default (a single retry)
	Criteria      []SuccessCriterion
	Parameters    []Parameter // Arazzo 1.1: passed to the workflowId target
	Reference     string
	Inherited     bool // merged in from the workflow-level defaults
}

// SourceDescription is one entry of the top-level `sourceDescriptions` array.
type SourceDescription struct {
	Name string
	URL  string
	Type string
}

// Workflow is one entry of the top-level `workflows` array.
type Workflow struct {
	WorkflowID     string
	Summary        string
	Description    string
	DependsOn      []string // workflowIds that must complete before this workflow runs
	Inputs         []InputProperty
	InputsDeclared bool            // the workflow has an `inputs` key, even when Inputs stays empty
	InputsRef      string          // raw `$ref` of the inputs schema, not resolved
	InputsSchema   any             // the `inputs` JSON Schema as authored, decoded to maps, slices and scalars
	Parameters     []Parameter     // workflow-level defaults, also merged into every step
	SuccessActions []SuccessAction // workflow-level defaults, also merged into every step
	FailureActions []FailureAction // workflow-level defaults, also merged into every step
	Steps          []Step
	Outputs        []OutputEntry
}

// OutputEntry preserves the ordered key/value pairs of an `outputs` block.
// YAML maps don't keep insertion order in Go's map[string]any, but the
// rendered HTML should display outputs in their declared order. An
// Arazzo 1.1 Selector Object value leaves Expression empty and sets
// Context, Selector, SelectorType and SelectorVersion instead.
type OutputEntry struct {
	Name            string
	Expression      string
	Context         string
	Selector        string
	SelectorType    string
	SelectorVersion string // Expression Type Object version; empty means the type's default
}

// Source returns the output's expression, or its Selector Object as
// "context selector" text.
func (o OutputEntry) Source() string {
	if o.Expression != "" || o.Context == "" {
		return o.Expression
	}
	return strings.TrimSpace(o.Context + " " + o.Selector)
}

// RuntimeExpression returns the output as one runtime expression: the
// expression itself, or an RFC 6901 jsonpointer Selector Object folded
// into its context as the #<pointer> suffix the expression grammar
// offers. ok is false for any other Selector Object.
func (o OutputEntry) RuntimeExpression() (string, bool) {
	if o.Expression != "" || o.Context == "" {
		return o.Expression, true
	}
	ctx := strings.TrimSpace(o.Context)
	if o.SelectorType != "jsonpointer" || (o.SelectorVersion != "" && o.SelectorVersion != "rfc6901") || strings.Contains(ctx, "#") {
		return "", false
	}
	switch {
	case o.Selector == "":
		return ctx, true
	case strings.HasPrefix(o.Selector, "/"):
		return ctx + "#" + o.Selector, true
	}
	return "", false
}

// Components holds the document's reusable objects (Components Object).
// Reusable `inputs` schemas are kept as authored, unresolved, in Inputs.
type Components struct {
	Inputs         map[string]any
	Parameters     map[string]Parameter
	SuccessActions map[string]SuccessAction
	FailureActions map[string]FailureAction
}

// ArazzoDocument is the root of a parsed Arazzo file.
type ArazzoDocument struct {
	Arazzo             string
	Title              string
	Summary            string
	Description        string
	Version            string
	SourceDescriptions []SourceDescription
	Workflows          []Workflow
	Components         Components
}

// ResolvedParameters filters out unresolved Reusable Object entries
// (Reference != ""): they carry no usable name/in/value and must not
// reach a request, so every consumer applies the same rule.
func ResolvedParameters(params []Parameter) []Parameter {
	out := make([]Parameter, 0, len(params))
	for _, p := range params {
		if p.Reference == "" {
			out = append(out, p)
		}
	}
	return out
}

// OwnParameters filters out the entries merged in from the
// workflow-level defaults, keeping only what the step declares itself.
func OwnParameters(params []Parameter) []Parameter {
	out := make([]Parameter, 0, len(params))
	for _, p := range params {
		if !p.Inherited {
			out = append(out, p)
		}
	}
	return out
}

// OutputNames joins the declared output names for a comment or message.
func OutputNames(outs []OutputEntry) string {
	names := make([]string, len(outs))
	for i, o := range outs {
		names[i] = o.Name
	}
	return strings.Join(names, ", ")
}

// InlineValues lists the values a step emits inline (parameter values
// and the request body after replacements), so a generator's
// unsupported-expression scan sees exactly what gets serialised.
func InlineValues(s Step, effectiveBody any) []any {
	values := make([]any, 0, len(s.Parameters)+1)
	for _, p := range s.Parameters {
		values = append(values, p.Value)
	}
	if s.RequestBody != nil {
		values = append(values, effectiveBody)
	}
	return values
}

// FileName returns the workflowId followed by ext, or an error when the id
// would name a file outside the output directory (path separators, dot-only,
// empty or reserved names) or hold a control character that a terminal
// would interpret: workflowId is free text in both Arazzo schemas.
func (w Workflow) FileName(ext string) (string, error) {
	name := w.WorkflowID + ext
	if strings.Trim(w.WorkflowID, ".") == "" || strings.ContainsAny(w.WorkflowID, `/\`) || strings.ContainsFunc(w.WorkflowID, unicode.IsControl) || !filepath.IsLocal(name) {
		return "", fmt.Errorf("workflowId %q cannot be used as a file name", w.WorkflowID)
	}
	return name, nil
}

// SuccessPath is the sequence of steps a run takes when every step
// succeeds, plus what that sequence leaves out.
type SuccessPath struct {
	Steps    []Step
	Skipped  []string // "step <id> <reason>" for each step off the path, in document order
	Warnings []string // onSuccess actions the path could not follow
}

// SuccessPath follows onSuccess from the first step: the first action
// without criteria decides (goto a stepId jumps, end stops, a goto to a
// workflowId stops with a warning), and a step without such an action
// falls through to the next step in document order, as the spec does
// when onSuccess is omitted. Revisiting a step stops the path.
func (w Workflow) SuccessPath() SuccessPath {
	index := make(map[string]int, len(w.Steps))
	for i, s := range w.Steps {
		if _, dup := index[s.StepID]; !dup {
			index[s.StepID] = i
		}
	}
	var path SuccessPath
	visited := make([]bool, len(w.Steps))
	for i := 0; i < len(w.Steps); {
		s := w.Steps[i]
		visited[i] = true
		path.Steps = append(path.Steps, s)
		next, warnings := w.nextOnSuccess(i, index)
		path.Warnings = append(path.Warnings, warnings...)
		if next >= 0 && next < len(w.Steps) && visited[next] {
			path.Warnings = append(path.Warnings, fmt.Sprintf("step %s goes back to step %s, already run; the path stops there", s.StepID, w.Steps[next].StepID))
			break
		}
		if next < 0 {
			break
		}
		i = next
	}
	targeted := w.gotoTargets()
	for i, s := range w.Steps {
		if visited[i] {
			continue
		}
		reason := "is not on the success path"
		if targeted[s.StepID] {
			reason = "is only reachable through onFailure/goto"
		}
		path.Skipped = append(path.Skipped, "step "+s.StepID+" "+reason)
	}
	return path
}

// nextOnSuccess returns the index of the step run after step i succeeds,
// -1 when the path ends there, and warnings for the actions the path
// cannot follow or passes over.
func (w Workflow) nextOnSuccess(i int, index map[string]int) (int, []string) {
	s := w.Steps[i]
	var warnings []string
	passedOver := false
	for _, a := range s.OnSuccess {
		if a.Reference != "" || len(a.Criteria) > 0 {
			passedOver = true
			continue
		}
		if passedOver && warnings == nil {
			warnings = []string{fmt.Sprintf("onSuccess actions of step %s with criteria or an unresolved reference are not evaluated; the first action without criteria is followed", s.StepID)}
		}
		switch {
		case a.Type == "end":
			return -1, warnings
		case a.Type == "goto" && a.WorkflowID != "":
			return -1, append(warnings, fmt.Sprintf("step %s hands over to workflow %s (goto workflowId), not supported; the path stops there", s.StepID, a.WorkflowID))
		case a.Type == "goto" && a.StepID != "":
			if target, ok := index[a.StepID]; ok {
				return target, warnings
			}
			return -1, append(warnings, fmt.Sprintf("step %s goes to unknown step %s; the path stops there", s.StepID, a.StepID))
		}
	}
	if len(s.OnSuccess) == 0 {
		return i + 1, nil
	}
	return i + 1, []string{fmt.Sprintf("no onSuccess action of step %s applies unconditionally; the path continues in document order", s.StepID)}
}

func (w Workflow) gotoTargets() map[string]bool {
	targeted := make(map[string]bool)
	for _, s := range w.Steps {
		for _, a := range s.OnSuccess {
			if a.Type == "goto" && a.StepID != "" {
				targeted[a.StepID] = true
			}
		}
		for _, a := range s.OnFailure {
			if a.StepID != "" {
				targeted[a.StepID] = true
			}
		}
	}
	return targeted
}
