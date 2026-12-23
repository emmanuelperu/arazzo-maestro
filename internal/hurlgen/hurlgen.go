// Package hurlgen renders an Arazzo workflow as a Hurl (.hurl) e2e
// test file.
//
// Mapping:
//
//	step                      -> one HTTP request block
//	step.outputs              -> [Captures]
//	step.successCriteria      -> the status line and [Asserts]
//	                             (simple conditions on $statusCode,
//	                             $response.body and $response.header
//	                             against a literal, joined by &&;
//	                             regex and RFC 9535 jsonpath criteria;
//	                             anything else stays a `# not checked:`
//	                             comment)
//	parameters in=header      -> header lines
//	parameters in=query       -> [QueryStringParams]
//	parameters in=path        -> substituted into the request URL
//	parameters in=cookie      -> [Cookies]
//	parameters in=querystring -> appended to the request URL
//	onFailure retry on itself -> [Options] retry / retry-interval
//
// Operation resolution goes through the oasresolver package: callers
// pass a map of source-description name to *oasresolver.Source. Short
// operationId forms ("listUsers") resolve when exactly one source is
// configured; the qualified form ("$sourceDescriptions.<name>.<id>")
// works with any number of sources, and operationPath references
// resolve their JSON pointer against the named source. Steps whose
// reference cannot be resolved emit a placeholder request line and a
// comment naming the unresolved reference, so the output stays valid
// Hurl that a human can patch. Steps that invoke another workflow
// (workflowId) emit an explicit not-supported comment and no request:
// a nested workflow is not one HTTP call, and a placeholder request
// would fail against the real endpoint.
//
// Arazzo runtime expressions are translated: $inputs.foo becomes
// {{foo}}, $steps.s.outputs.o becomes {{s_o}}, $response.body#/x/y
// becomes `jsonpath "$.x.y"`, and the spec's embedded {$expr} form is
// interpolated in place. A step-output reference only translates when
// the producing step actually emits the capture: outputs of a
// workflowId step (no request, no [Captures]) and undeclared outputs
// stay untranslated and flagged, so the file never references a Hurl
// variable nothing defines. A #/<json-pointer> sub-access on a step
// output becomes a derived capture at the producing step (the pointer
// folded into the source jsonpath); on an input it stays untranslated
// and flagged, because Hurl offers no render-time sub-access on a
// variable (member access on a structured value is unrenderable and
// placeholder filters are silently ignored, both verified against
// hurl 8.1.0). Unknown forms pass through unchanged.
//
// The request host is never hard-coded: every request line is prefixed
// with the {{baseUrl}} Hurl variable, so the same .hurl file can run
// against any environment by passing `hurl --variable baseUrl=<endpoint>`.
// A workflow calling several OpenAPI sources gets one variable per
// source instead, baseUrl_<source>, so each API can live on its own host.
// The OpenAPI `servers:` URL, when present, is surfaced in the header as
// the documented default rather than baked into the requests.
package hurlgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	neturl "net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/emmanuelperu/arazzo-maestro/internal/expr"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/payload"
)

// MinVersion is the oldest Hurl release the generated files are tested with.
const MinVersion = "8.1.0"

// Generate renders the workflow as a Hurl test file.
//
// sources is keyed by Arazzo sourceDescription name; the caller is
// expected to have loaded each one via oasresolver.Load. A nil or
// empty map is accepted, in which case every step is rendered with an
// unresolved placeholder.
func Generate(wf model.Workflow, sources map[string]*oasresolver.Source) (string, error) {
	wf = oasresolver.WithCredentials(wf, sources)
	bases, err := BaseURLVars(wf, sources)
	if err != nil {
		return "", err
	}
	// Base URL variables cover every source of the workflow, including
	// steps off the success path, so they do not depend on the branching.
	path := wf.SuccessPath()
	wf.Steps = path.Steps
	var b strings.Builder
	tr := newTranslator(wf, sources, bases)
	writeHeader(&b, wf, bases, path, tr.inputs)
	for i, step := range wf.Steps {
		if i > 0 {
			b.WriteString("\n")
		}
		tr.writeStep(&b, step)
		tr.emitted[step.StepID] = true
	}
	return b.String(), nil
}

// BaseURLVar is a Hurl variable a generated file reads a host from.
type BaseURLVar struct {
	Name    string // the Hurl variable
	Source  string // its sourceDescriptions name, "" when no step resolves one
	Default string // the OpenAPI servers URL, documentation only
}

// BaseURLVars returns the base-URL variables Generate emits: the single
// baseUrl when the requests target at most one source, else one
// baseUrl_<source> per source, so each API can run on its own host.
func BaseURLVars(wf model.Workflow, sources map[string]*oasresolver.Source) ([]BaseURLVar, error) {
	srcs := oasresolver.WorkflowSources(wf, sources)
	if len(srcs) <= 1 {
		single := BaseURLVar{Name: "baseUrl", Default: oasresolver.DefaultBaseURL(wf, sources)}
		if len(srcs) == 1 {
			single.Source = srcs[0].Name
		}
		return []BaseURLVar{single}, nil
	}
	out := make([]BaseURLVar, 0, len(srcs))
	owner := map[string]string{}
	for _, src := range srcs {
		name := "baseUrl_" + sanitizeVar(src.Name)
		if other, taken := owner[name]; taken {
			return nil, fmt.Errorf("sources %q and %q both map to the Hurl variable %s; rename one", other, src.Name, name)
		}
		owner[name] = src.Name
		out = append(out, BaseURLVar{Name: name, Source: src.Name, Default: src.Default})
	}
	return out, nil
}

// baseFor returns the base-URL placeholder of the step's source; a step
// whose source is unknown falls back to the first variable.
func (tr *translator) baseFor(s model.Step) string {
	if name, ok := oasresolver.StepSource(s, tr.sources); ok {
		if v, ok := tr.bases[name]; ok {
			return "{{" + v + "}}"
		}
	}
	return "{{" + tr.fallbackBase + "}}"
}

// capture is one [Captures] entry. Besides the step outputs, a derived
// capture is emitted at the step producing an output that a later
// reference sub-accesses with a #/<json-pointer> suffix: the pointer is
// folded into the source jsonpath, because Hurl placeholders cannot
// navigate a structured capture at render time (member access and
// filters on an Object value fail, verified against hurl 8.1.0).
type capture struct {
	name  string
	query string
	expr  string // the Arazzo output expression, empty on a derived capture
}

// translator carries the per-Generate state the expression translation
// needs: the loaded sources, the unquoted-input set, the outputs that
// will actually be captured, the steps already written (a step only sees
// the captures of earlier steps), and the derived captures planned by
// the pre-scan.
type translator struct {
	sources       map[string]*oasresolver.Source
	unquoted      map[string]bool
	captures      map[string]map[string]capture // stepID -> output name -> capture
	emitted       map[string]bool               // stepIDs already written
	derived       map[string]string             // trimmed raw expression -> derived capture name
	derivedByStep map[string][]capture
	bases         map[string]string // source name -> base-URL variable
	fallbackBase  string
	inputs        map[string]string // input name -> Hurl variable
}

// hurlFunctions are Hurl's built-in template functions: {{newUuid}}
// calls the function, so no variable may take their names (hurl 8.1.0
// refuses `--variable getEnv=1`).
var hurlFunctions = []string{"newUuid", "newDate", "getEnv"}

// newTranslator names the outputs that will get a [Captures] entry and
// pre-scans the workflow for $steps output references carrying a
// #/<json-pointer> suffix, planning one derived capture per distinct
// (output, pointer) pair at the producing step. Capture names are unique
// across the base-URL variables, the inputs and each other, since Hurl
// has a single variable namespace.
func newTranslator(wf model.Workflow, sources map[string]*oasresolver.Source, bases []BaseURLVar) *translator {
	tr := &translator{
		sources:       sources,
		unquoted:      nonStringInputs(wf.Inputs),
		captures:      make(map[string]map[string]capture, len(wf.Steps)),
		emitted:       make(map[string]bool, len(wf.Steps)),
		derived:       make(map[string]string),
		derivedByStep: make(map[string][]capture),
		bases:         make(map[string]string, len(bases)),
		fallbackBase:  bases[0].Name,
		inputs:        make(map[string]string, len(wf.Inputs)),
	}
	taken := make(map[string]bool)
	for _, v := range bases {
		tr.bases[v.Source] = v.Name
		taken[v.Name] = true
	}
	for _, in := range wf.Inputs {
		tr.inputs[in.Name] = in.Name
		taken[in.Name] = true
	}
	for _, fn := range hurlFunctions {
		if _, declared := tr.inputs[fn]; declared {
			tr.inputs[fn] = claimVar(taken, fn)
		}
		taken[fn] = true
	}

	// Outputs per step, excluding workflow-invoking and AsyncAPI steps:
	// those emit no request, so their outputs are never captured and references to
	// them must stay visibly untranslated, like unsupported output expressions.
	for _, step := range wf.Steps {
		if step.WorkflowID != "" || step.IsAsync() {
			continue
		}
		caps := make(map[string]capture, len(step.Outputs))
		for _, o := range step.Outputs {
			if query, src, ok := captureQuery(o); ok {
				caps[o.Name] = capture{name: claimVar(taken, hurlVar(step.StepID+"_"+o.Name)), query: query, expr: src}
			}
		}
		tr.captures[step.StepID] = caps
	}

	earlier := make(map[string]bool, len(wf.Steps))
	for _, step := range wf.Steps {
		if step.WorkflowID != "" || step.IsAsync() {
			earlier[step.StepID] = true
			continue
		}
		// Match what writeStep serialises: unresolved reusable parameters
		// are dropped there, so their values must not plan captures.
		step.Parameters = model.ResolvedParameters(step.Parameters)
		var effective any
		if step.RequestBody != nil {
			effective, _ = payload.ApplyDecoded(step.RequestBody.Payload, step.RequestBody.Replacements)
		}
		for _, value := range model.InlineValues(step, effective) {
			for _, ref := range expr.CollectRefs(value) {
				tr.planDerivedCapture(ref, taken, earlier)
			}
		}
		earlier[step.StepID] = true
	}
	return tr
}

// claimVar returns base, or base_<n> when taken, and marks it taken.
func claimVar(taken map[string]bool, base string) string {
	name := base
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	taken[name] = true
	return name
}

// planDerivedCapture registers a derived capture for one referenced
// expression when it is a pointer sub-access on a translatable output of
// an earlier step; anything else is left for the unsupported-expression
// scan.
func (tr *translator) planDerivedCapture(ref string, taken, earlier map[string]bool) {
	key := strings.TrimSpace(ref)
	if _, done := tr.derived[key]; done {
		return
	}
	e := expr.Parse(ref)
	if e.Kind != expr.KindStepOutput || !e.HasPointer || !earlier[e.Name] {
		return
	}
	if !hurlVarSafe(e.Name) || !hurlVarSafe(e.OutputName) {
		return
	}
	c, declared := tr.captures[e.Name][e.OutputName]
	if !declared {
		return
	}
	// Fold the reference pointer into the source capture: only a
	// $response.body output has a JSON document to point into.
	src := expr.Parse(c.expr)
	if src.Kind != expr.KindResponseBody {
		return
	}
	pointer := e.Pointer
	if src.HasPointer {
		pointer = src.Pointer + "/" + e.Pointer
	}
	path, ok := jsonPointerToJSONPath(pointer)
	if !ok {
		return
	}
	name := claimVar(taken, c.name+"_"+sanitizeVar(e.Pointer))
	tr.derived[key] = name
	tr.derivedByStep[e.Name] = append(tr.derivedByStep[e.Name], capture{
		name:  name,
		query: `jsonpath "` + path + `"`,
	})
}

// sanitizeVar maps a JSON-pointer body to a Hurl-variable-safe suffix.
func sanitizeVar(s string) string {
	return strings.ReplaceAll(hurlVar(s), "-", "_")
}

// hurlVar maps a name to Hurl's variable alphabet [A-Za-z0-9_-].
func hurlVar(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			return r
		}
		return '_'
	}, s)
}

// nonStringInputs lists the inputs whose body templates are emitted
// without quotes so the substituted value keeps its JSON type.
func nonStringInputs(inputs []model.InputProperty) map[string]bool {
	m := make(map[string]bool)
	for _, in := range inputs {
		switch in.Type {
		case "number", "integer", "boolean":
			m[in.Name] = true
		}
	}
	return m
}

func writeHeader(b *strings.Builder, wf model.Workflow, bases []BaseURLVar, path model.SuccessPath, inputVars map[string]string) {
	writeComment(b, "Workflow: %s", wf.WorkflowID)
	if wf.Summary != "" {
		writeComment(b, "%s", wf.Summary)
	}
	b.WriteString("#\n# Requires Hurl " + MinVersion + " or later.\n")
	if len(bases) == 1 {
		b.WriteString("#\n# Base URL (required): pass via `hurl --variable baseUrl=<endpoint>`\n")
		if bases[0].Default != "" {
			writeComment(b, "  default (OpenAPI servers): %s", bases[0].Default)
		}
	} else {
		b.WriteString("#\n# Base URLs (required, one per OpenAPI source): pass via `hurl --variable <name>=<endpoint>`\n")
		for _, v := range bases {
			line := fmt.Sprintf("  - %s (source %s)", v.Name, v.Source)
			if v.Default != "" {
				line += ", default (OpenAPI servers): " + v.Default
			}
			writeComment(b, "%s", line)
		}
	}
	if checked, total := criteriaCounts(wf.Steps); total > 0 {
		fmt.Fprintf(b, "#\n# Success criteria: %d of %d checked", checked, total)
		if checked < total {
			b.WriteString("; the others stay `# not checked:` comments")
		}
		b.WriteString("\n")
	}
	if len(path.Warnings)+len(path.Skipped) > 0 {
		b.WriteString("#\n")
	}
	for _, w := range path.Warnings {
		writeComment(b, "warning: %s", w)
	}
	for _, s := range path.Skipped {
		writeComment(b, "not generated: %s", s)
	}
	if len(wf.Inputs) > 0 {
		b.WriteString("#\n# Inputs (pass via `hurl --variable name=value`):\n")
		dotted := false
		for _, in := range wf.Inputs {
			if v := inputVars[in.Name]; v != in.Name {
				writeComment(b, "  - %s (%s): input %s, renamed because Hurl reserves the name", v, in.TypeLabel(), in.Name)
			} else {
				writeComment(b, "  - %s (%s)", in.Name, in.TypeLabel())
			}
			dotted = dotted || strings.ContainsRune(in.Name, '.')
		}
		if dotted {
			b.WriteString("#   note: dotted input names cannot become Hurl variables; their references stay literal\n")
		}
	}
	b.WriteString("\n")
}

func (tr *translator) writeStep(b *strings.Builder, s model.Step) {
	writeComment(b, "Step: %s", s.StepID)
	if s.Description != "" {
		writeComment(b, "%s", strings.TrimSpace(s.Description))
	}
	for _, n := range s.Notes {
		writeComment(b, "%s", n)
	}
	if s.WorkflowID != "" {
		fmt.Fprintf(b, "# not supported: this step invokes workflow %q (workflowId); no request generated\n", s.WorkflowID)
		// Workflow-level parameter defaults reach every step, so only the
		// step's own parameters justify the warning.
		if len(model.OwnParameters(s.Parameters)) > 0 {
			b.WriteString("# warning: parameters are not forwarded to the invoked workflow\n")
		}
		if len(s.Outputs) > 0 {
			writeComment(b, "warning: outputs %s are not captured; later references to them stay unresolved", model.OutputNames(s.Outputs))
		}
		return
	}
	if s.IsAsync() {
		writeComment(b, "not supported: %s; no message sent or received, no request generated", s.AsyncKind())
		if len(s.Outputs) > 0 {
			writeComment(b, "warning: outputs %s are not captured; later references to them stay unresolved", model.OutputNames(s.Outputs))
		}
		return
	}

	for _, p := range s.Parameters {
		if p.Reference != "" {
			writeComment(b, "unresolved component reference (parameter dropped): %s", p.Reference)
		}
	}
	// s is a copy: dropping unresolved entries here, before the scan,
	// keeps the unsupported-expression comments and every writer below
	// (headers, query, path, cookies, body) consistent with the
	// dropped-comment above.
	s.Parameters = model.ResolvedParameters(s.Parameters)

	// Apply payload replacements once, up front: the unsupported-expression
	// scan and the serialised body must agree on the same (post-replacement)
	// payload.
	var effective any
	var unresolved []string
	if s.RequestBody != nil {
		effective, unresolved = payload.ApplyDecoded(s.RequestBody.Payload, s.RequestBody.Replacements)
	}
	for _, e := range expr.UnsupportedInline(model.InlineValues(s, effective), tr.translateInlineExpr) {
		writeComment(b, "unsupported expression (not translated): %s", e)
	}

	op, method, url, ok := tr.resolveRequestLine(s)
	if !ok {
		method = "GET"
		if s.OperationPath != "" {
			writeComment(b, "unresolved operationPath: %s", s.OperationPath)
			// The raw reference carries JSON-pointer escapes and braces, so
			// the placeholder URL names the step instead; escaping keeps the
			// request line one URL token whatever the stepId contains.
			url = tr.baseFor(s) + "/__unresolved__/" + neturl.PathEscape(s.StepID)
		} else {
			writeComment(b, "unresolved operationId: %s", s.OperationID)
			url = tr.baseFor(s) + "/__unresolved__/" + neturl.PathEscape(s.OperationID)
		}
	}
	if qs := tr.querystringValue(s.Parameters); qs != "" {
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		url += sep + qs
	}
	fmt.Fprintf(b, "%s %s\n", method, url)

	// Effective content type for the body: explicit Arazzo value, else the
	// targeted operation's declared type (Arazzo defers to it when omitted).
	ct, ctKnown := "", false
	if s.RequestBody != nil {
		ct, ctKnown = oasresolver.EffectiveContentType(s.RequestBody.ContentType, op.RequestContentTypes())
	}

	tr.writeHeaders(b, s.Parameters)
	if ctKnown && !hasSentHeader(s.Parameters, "content-type") && !headerNotSent(b, "Content-Type", ct) {
		fmt.Fprintf(b, "Content-Type: %s\n", literalValueEscaper.Replace(ct))
	}
	writeRetry(b, s)
	tr.writeQuery(b, s.Parameters)
	tr.writeCookies(b, s.Parameters)
	tr.writeBody(b, s.RequestBody, effective, unresolved, ct, ctKnown)

	writeResponse(b, s.SuccessCriteria, func() { tr.writeCaptures(b, s.StepID, s.Outputs) })
}

func (tr *translator) writeHeaders(b *strings.Builder, params []model.Parameter) {
	for _, p := range params {
		if p.In != "header" {
			continue
		}
		if p.Name == "" {
			writeEmptyKeyComment(b, "header parameter")
			continue
		}
		if headerNotSent(b, p.Name, paramText(p.Value)) {
			continue
		}
		fmt.Fprintf(b, "%s: %s\n", hurlKey(p.Name), tr.renderEscaped(p.Value, lineValue, `\u{7b}`))
	}
}

func (tr *translator) writeQuery(b *strings.Builder, params []model.Parameter) {
	first := true
	for _, p := range params {
		if p.In != "query" {
			continue
		}
		if p.Name == "" {
			writeEmptyKeyComment(b, "query parameter")
			continue
		}
		if first {
			b.WriteString("[QueryStringParams]\n")
			first = false
		}
		fmt.Fprintf(b, "%s: %s\n", hurlKey(p.Name), tr.renderEscaped(p.Value, lineValue, `\u{7b}`))
	}
}

func (tr *translator) writeCookies(b *strings.Builder, params []model.Parameter) {
	first := true
	for _, p := range params {
		if p.In != "cookie" {
			continue
		}
		if p.Name == "" {
			writeEmptyKeyComment(b, "cookie parameter")
			continue
		}
		if first {
			b.WriteString("[Cookies]\n")
			first = false
		}
		fmt.Fprintf(b, "%s: %s\n", hurlKey(p.Name), tr.renderEscaped(p.Value, lineValue, `\u{7b}`))
	}
}

// querystringValue returns the rendered value of the querystring
// parameter, the spec's whole-query-string location, escaped as one
// request-line token, or "".
func (tr *translator) querystringValue(params []model.Parameter) string {
	for _, p := range params {
		if p.In == "querystring" {
			return tr.renderEscaped(p.Value, func(s string) string { return escapeOutsideTemplates(s, queryLineEscape) }, "%7B")
		}
	}
	return ""
}

// writeBody emits the body block from the already-replacement-applied
// payload (effective) and the unresolved replacement targets, both
// computed once by writeStep so the inline scan and the serialised body
// stay in sync.
func (tr *translator) writeBody(b *strings.Builder, body *model.RequestBody, effective any, unresolved []string, ct string, ctKnown bool) {
	if body == nil {
		return
	}
	if ctKnown {
		writeComment(b, "requestBody content-type: %s", ct)
	} else {
		b.WriteString("# requestBody content-type: unknown (omitted by Arazzo; the operation declares none or several non-JSON types)\n")
	}
	for _, r := range body.Replacements {
		writeComment(b, "replacement: %s = %s", r.Target, compactValue(r.Value))
		if !payload.PointerTarget(r) {
			writeComment(b, "warning: replacement target %q not applied: %s targets are not supported", r.Target, r.TargetSelectorType)
		}
	}
	for _, u := range unresolved {
		fmt.Fprintf(b, "# warning: replacement target %q did not resolve in the payload\n", u)
	}
	if form, ok := effective.(map[string]any); ok && len(form) > 0 && isFormMediaType(ct) {
		tr.writeFormParams(b, form)
		return
	}
	text, bracesEscaped := tr.serialiseBody(effective, ct)
	if !bracesEscaped && payloadHasLiteralBraces(effective) {
		b.WriteString("# warning: literal '{{' in the body is interpreted by Hurl templating at run time\n")
	}
	if strings.Contains(text, "```") {
		// A multiline body cannot contain its own fence; a oneline
		// string can, escaped.
		fmt.Fprintf(b, "`%s`\n", onelineEscaper.Replace(text))
		return
	}
	fmt.Fprintf(b, "```\n%s\n```\n", text)
}

// writeFormParams emits a mapping payload as [FormParams], which Hurl
// form-encodes; keys are sorted for a stable output.
func (tr *translator) writeFormParams(b *strings.Builder, form map[string]any) {
	first := true
	for _, k := range slices.Sorted(maps.Keys(form)) {
		if k == "" {
			writeEmptyKeyComment(b, "form field")
			continue
		}
		if first {
			b.WriteString("[FormParams]\n")
			first = false
		}
		fmt.Fprintf(b, "%s: %s\n", hurlKey(k), tr.renderEscaped(form[k], lineValue, `\u{7b}`))
	}
}

func isFormMediaType(ct string) bool {
	base, _, _ := strings.Cut(ct, ";")
	return strings.EqualFold(strings.TrimSpace(base), "application/x-www-form-urlencoded")
}

var (
	// valueEscaper escapes a header, query, cookie or form value: an
	// unescaped '#' starts a Hurl comment and a backslash an escape.
	valueEscaper = strings.NewReplacer(append([]string{`\`, `\\`, "#", `\#`}, controlEscapes()...)...)
	// literalValueEscaper escapes a value that holds no template, so a
	// '{{' in it is sent as text rather than rendered.
	literalValueEscaper = strings.NewReplacer(append([]string{`\`, `\\`, "#", `\#`, "{", `\u{7b}`}, controlEscapes()...)...)
	onelineEscaper      = strings.NewReplacer(append([]string{`\`, `\\`, "`", "\\`"}, controlEscapes()...)...)
	// templateRe matches only the variable syntax the translator emits, so
	// any other brace span (one holding a newline, say) is escaped.
	templateRe    = regexp.MustCompile(`\{\{[A-Za-z0-9_.-]+\}\}`)
	pathParamRe   = regexp.MustCompile(`\{([^{}/]+)\}`)
	commentBreaks = strings.NewReplacer("\r\n", "\n# ", "\n", "\n# ", "\r", "\n# ")
)

// controlEscapes returns strings.NewReplacer pairs writing every C0 and
// C1 control character as a Hurl value escape (\n, \r, \t or \u{..}), so
// no raw control byte reaches the file.
func controlEscapes() []string {
	var pairs []string
	for r := rune(0); r <= 0x9f; r++ {
		if !unicode.IsControl(r) {
			continue
		}
		esc := map[rune]string{'\n': `\n`, '\r': `\r`, '\t': `\t`}[r]
		if esc == "" {
			esc = fmt.Sprintf(`\u{%x}`, r)
		}
		pairs = append(pairs, string(r), esc)
	}
	return pairs
}

// queryLineEscape keeps a raw query string one request-line token: a
// space or control character would end it, a '#' start a comment, a '\'
// an escape and a '{' a template.
func queryLineEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("# \\{}", r) || unicode.IsControl(r) {
			for _, c := range []byte(string(r)) {
				fmt.Fprintf(&b, "%%%02X", c)
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// headerNotSent writes a comment and reports true when the header is not
// valid HTTP.
func headerNotSent(b *strings.Builder, name, value string) bool {
	problem := oasresolver.HeaderProblem(name, value)
	if problem != "" {
		writeComment(b, "not sent: header %q = %q: %s", name, value, problem)
	}
	return problem != ""
}

// lineValue escapes a header, query, cookie or form value; Hurl trims
// the raw edge spaces of a value, so those become \u{20}.
func lineValue(s string) string {
	v := valueEscaper.Replace(s)
	inner := strings.Trim(v, " ")
	if inner == v {
		return v
	}
	lead := len(v) - len(strings.TrimLeft(v, " "))
	trail := len(v) - len(strings.TrimRight(v, " "))
	if inner == "" {
		lead, trail = len(v), 0
	}
	return strings.Repeat(`\u{20}`, lead) + inner + strings.Repeat(`\u{20}`, trail)
}

// writeEmptyKeyComment names an entry left out because Hurl has no empty
// key.
func writeEmptyKeyComment(b *strings.Builder, what string) {
	writeComment(b, "not sent: %s with an empty name (Hurl keys cannot be empty)", what)
}

// hurlKey writes a document name as a Hurl key that Hurl reads back
// unchanged. Hurl's key grammar takes a small literal alphabet; anything
// else either fails to parse or carries meaning (':' ends the key, '#'
// starts a comment, '{{' a template, a newline a new line, a leading '['
// a section), so it becomes a \u{...} escape (accepted in keys by hurl
// 8.1.0).
func hurlKey(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("_-.@$]", r), r == '[' && i > 0:
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, `\u{%x}`, r)
		}
	}
	return b.String()
}

// comment renders text as Hurl comment lines, so a newline in
// user-supplied text can never start a request line.
func comment(text string) string {
	return "# " + commentBreaks.Replace(text)
}

func writeComment(b *strings.Builder, format string, args ...any) {
	b.WriteString(comment(fmt.Sprintf(format, args...)) + "\n")
}

// escapeOutsideTemplates applies escape to s except inside {{...}}
// templates, which Hurl renders at run time.
func escapeOutsideTemplates(s string, escape func(string) string) string {
	var b strings.Builder
	last := 0
	for _, loc := range templateRe.FindAllStringIndex(s, -1) {
		b.WriteString(escape(s[last:loc[0]]))
		b.WriteString(s[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(escape(s[last:]))
	return b.String()
}

// compactValue renders a value as compact JSON, without HTML escaping,
// as k6gen sends it; Go's default formatting when it does not marshal.
func compactValue(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err == nil {
		return strings.TrimSuffix(buf.String(), "\n")
	}
	return fmt.Sprintf("%v", v)
}

// paramText is the wire text of a parameter value: strings as is, other
// values as JSON, never Go's %v syntax.
func paramText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return compactValue(v)
}

// hasSentHeader reports whether the step sends a header parameter with
// this name (case-insensitive), so a derived Content-Type never
// duplicates an explicit one, yet replaces one left out as invalid.
func hasSentHeader(params []model.Parameter, name string) bool {
	for _, p := range params {
		if p.In == "header" && strings.EqualFold(p.Name, name) && oasresolver.HeaderProblem(p.Name, paramText(p.Value)) == "" {
			return true
		}
	}
	return false
}

// payloadHasLiteralBraces reports whether any string in the payload
// contains '{{' before translation: outside a JSON body Hurl has no
// escape for literal moustaches, so such data collides with templating
// at run time.
func payloadHasLiteralBraces(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.Contains(t, "{{")
	case map[string]any:
		for _, val := range t {
			if payloadHasLiteralBraces(val) {
				return true
			}
		}
	case []any:
		for _, val := range t {
			if payloadHasLiteralBraces(val) {
				return true
			}
		}
	}
	return false
}

// serialiseBody turns the requestBody payload into the text of the Hurl
// body block, with runtime expressions translated to Hurl templates. A
// structured payload is written as JSON whatever the content type, as
// k6gen does. bracesEscaped reports whether literal '{{' were escaped,
// which only a JSON content type allows: the server decodes \u007b.
func (tr *translator) serialiseBody(payload any, ct string) (text string, bracesEscaped bool) {
	if s, ok := payload.(string); ok {
		return tr.renderValue(s), false
	}
	jsonType := strings.Contains(strings.ToLower(ct), "json")
	if out, err := tr.jsonBodyWithTemplates(payload, jsonType); err == nil {
		return out, jsonType
	}
	return fmt.Sprintf("%v", tr.translateBodyExprs(payload)), false
}

// jsonBodyWithTemplates marshals the payload with expressions swapped
// for sentinels absent from the payload itself, so a literal string can
// never be mistaken for a template. jsonEscapes enables the \u escapes
// that only a JSON-decoding server reads back as the original text.
func (tr *translator) jsonBodyWithTemplates(payload any, jsonEscapes bool) (string, error) {
	probe, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	base := "__arazzo_tpl_"
	for strings.Contains(string(probe), base) {
		base = "_" + base
	}
	var repls []string
	swapped := tr.swapBodyExprs(payload, base, &repls)
	// No HTML escaping: \u003c is only undone by a JSON decoder, and
	// k6gen sends the same characters as is.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(swapped); err != nil {
		return "", err
	}
	out := strings.TrimSuffix(buf.String(), "\n")
	for i, repl := range repls {
		out = strings.Replace(out, fmt.Sprintf("%q", fmt.Sprintf("%s%d__", base, i)), repl, 1)
	}
	// A literal '{' opening '{{' becomes the JSON escape \u007b: Hurl
	// sends the text as is, so it no longer reads as a template, and the
	// server decodes the same string. A backtick becomes \u0060 for the
	// same reason: a literal ``` would close the Hurl body fence.
	if !jsonEscapes {
		return strings.ReplaceAll(out, base+"lbrace__", "{"), nil
	}
	out = strings.ReplaceAll(out, base+"lbrace__", `\u007b`)
	return strings.ReplaceAll(out, "`", `\u0060`), nil
}

// markLiteralBraces replaces each '{' followed by another '{' with the
// sentinel, before embedded expressions are translated into templates.
func markLiteralBraces(s, sentinel string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '{' && i+1 < len(s) && s[i+1] == '{' {
			b.WriteString(sentinel)
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func (tr *translator) swapBodyExprs(v any, base string, repls *[]string) any {
	switch t := v.(type) {
	case string:
		tpl := tr.translateInlineExpr(t)
		if tpl == t {
			// Not a whole-string expression: translate the spec's
			// embedded {$expr} occurrences in place; the result stays
			// a plain string.
			out, _ := tr.translateEmbedded(markLiteralBraces(t, base+"lbrace__"))
			return out
		}
		repl := `"` + tpl + `"`
		if e := strings.TrimSpace(t); strings.HasPrefix(e, "$inputs.") && tr.unquoted[strings.TrimPrefix(e, "$inputs.")] {
			repl = tpl
		}
		*repls = append(*repls, repl)
		return fmt.Sprintf("%s%d__", base, len(*repls)-1)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[markLiteralBraces(k, base+"lbrace__")] = tr.swapBodyExprs(val, base, repls)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = tr.swapBodyExprs(val, base, repls)
		}
		return out
	default:
		return v
	}
}

func (tr *translator) translateBodyExprs(v any) any {
	switch t := v.(type) {
	case string:
		return tr.renderValue(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = tr.translateBodyExprs(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = tr.translateBodyExprs(val)
		}
		return out
	default:
		return v
	}
}

// writeResponse emits the status line and the [Asserts] block. A single
// `$statusCode == N` criterion becomes the `HTTP N` status line; every
// other translatable criterion becomes one or more asserts, and the rest
// stay `# not checked:` comments so a partial translation is visible.
// writeResponse writes the status line, then the captures (hurlfmt's
// canonical order puts [Captures] before [Asserts]), then the asserts.
func writeResponse(b *strings.Builder, crits []model.SuccessCriterion, writeCaptures func()) {
	status := "*"
	var lines []string
	statusEq := 0
	for _, c := range crits {
		if _, ok := statusEquality(c); ok {
			statusEq++
		}
	}
	for _, c := range crits {
		if code, ok := statusEquality(c); ok && statusEq == 1 {
			status = code
			continue
		}
		asserts, ok := criterionAsserts(c)
		if !ok {
			asserts = []string{comment("not checked: " + c.Describe())}
		}
		lines = append(lines, asserts...)
	}
	fmt.Fprintf(b, "\nHTTP %s\n", status)
	writeCaptures()
	if len(lines) == 0 {
		return
	}
	b.WriteString("[Asserts]\n")
	for _, l := range lines {
		b.WriteString(l + "\n")
	}
}

// writeRetry turns an onFailure retry on the step itself into Hurl
// options, so the request is polled until its asserts pass. Without a
// checked criterion Hurl has nothing to retry on, so the retry is named
// instead.
func writeRetry(b *strings.Builder, s model.Step) {
	a, limit, ok := s.SelfRetry()
	if !ok || limit <= 0 {
		return
	}
	checked := false
	for _, c := range s.SuccessCriteria {
		if _, ok := criterionAsserts(c); ok {
			checked = true
		}
	}
	if !checked {
		fmt.Fprintf(b, "# not retried: onFailure %q, no success criterion is checked\n", a.Name)
		return
	}
	if len(a.Criteria) > 0 {
		conds := make([]string, len(a.Criteria))
		for i, c := range a.Criteria {
			conds[i] = c.Describe()
		}
		writeComment(b, "retry approximated: Hurl retries on any failed assert, Arazzo only when %s", strings.Join(conds, " and "))
	}
	wait := a.RetryAfter
	if math.IsInf(wait, 0) || math.IsNaN(wait) {
		wait = 0
	}
	fmt.Fprintf(b, "[Options]\nretry: %d\nretry-interval: %dms\n", limit, max(0, int(math.Round(wait*1000))))
}

// statusEquality reports the code of a criterion that is exactly one
// `$statusCode == N` with N an HTTP status code, the form Hurl expresses
// as the status line; any other N stays a `status ==` assert.
func statusEquality(c model.SuccessCriterion) (string, bool) {
	if !c.IsSimple() {
		return "", false
	}
	cond, ok := expr.ParseCondition(c.Condition)
	if !ok || cond.Subject != expr.SubjectStatus || cond.Op != "==" || !translatable(cond) {
		return "", false
	}
	if code, err := strconv.Atoi(cond.Value); err != nil || code < 100 || code > 599 {
		return "", false
	}
	return cond.Value, true
}

// criterionAsserts translates a criterion into the Hurl assert lines that
// together check it, or ok=false when any part of it has no faithful
// Hurl form, so a criterion is never half-checked.
func criterionAsserts(c model.SuccessCriterion) ([]string, bool) {
	switch {
	case c.IsSimple():
		conds, ok := expr.ParseConjunction(c.Condition)
		if !ok {
			return nil, false
		}
		lines := make([]string, len(conds))
		for i, cond := range conds {
			if !translatable(cond) {
				return nil, false
			}
			lines[i] = hurlAssert(cond)
		}
		return lines, true
	case c.Type == "regex":
		return regexAsserts(c)
	case c.Type == "jsonpath":
		return jsonpathAssert(c)
	}
	return nil, false
}

// translatable reports whether a simple condition maps to a Hurl assert:
// Hurl literals have no exponent form and no ordering on strings,
// booleans or null.
func translatable(cond expr.Condition) bool {
	ordering := cond.Op != "==" && cond.Op != "!="
	switch {
	case cond.Kind == expr.LiteralNumber && strings.ContainsAny(cond.Value, "eE"):
		return false
	case ordering && cond.Kind != expr.LiteralNumber:
		return false
	case cond.Subject == expr.SubjectBody && cond.HasPointer:
		_, ok := jsonPointerToJSONPath(cond.Pointer)
		return ok
	}
	return true
}

// regexAsserts checks a regex criterion with Hurl's unanchored `matches`,
// as the spec applies the pattern to the context value. Hurl uses the
// Rust regex syntax, which like Go's RE2 has no lookaround or
// backreference, so a pattern Go cannot compile stays a comment instead
// of failing the run with a parse error. Embedded {$...} expressions are
// left untranslated: Hurl does not template inside a regex literal.
func regexAsserts(c model.SuccessCriterion) ([]string, bool) {
	if strings.Contains(c.Condition, "{$") || !rustRegexBracesOK(c.Condition) {
		return nil, false
	}
	if _, err := regexp.Compile(c.Condition); err != nil {
		return nil, false
	}
	subj, ok := expr.ParseSubject(c.Context)
	if !ok {
		return nil, false
	}
	re := "/" + escapeRegexSlashes(c.Condition) + "/"
	switch {
	case subj.Subject == expr.SubjectStatus:
		return []string{"status toString matches " + re}, true
	case subj.Subject == expr.SubjectHeader:
		return []string{fmt.Sprintf("header %q matches %s", subj.HeaderName, re)}, true
	case !subj.HasPointer:
		return []string{"body matches " + re}, true
	}
	path, ok := jsonPointerToJSONPath(subj.Pointer)
	if !ok {
		return nil, false
	}
	// toString renders null as "null", but the spec fails a null context,
	// hence the explicit guard.
	return []string{
		fmt.Sprintf("jsonpath %q != null", path),
		fmt.Sprintf("jsonpath %q toString matches %s", path, re),
	}, true
}

// jsonpathAssert checks a jsonpath criterion with `exists`, which passes
// on a non-empty nodelist (a node holding null or false included) and
// fails on an empty one, the spec's truthiness rule. Hurl implements
// RFC 9535, so other JSONPath variants stay comments, and only the whole
// response body is a context Hurl can query.
func jsonpathAssert(c model.SuccessCriterion) ([]string, bool) {
	if c.TypeVersion != "" && c.TypeVersion != "rfc9535" {
		return nil, false
	}
	query := strings.TrimSpace(c.Condition)
	if strings.TrimSpace(c.Context) != "$response.body" || !strings.HasPrefix(query, "$") || strings.Contains(query, "{$") {
		return nil, false
	}
	// %q escapes a non-printable rune Go-style (\x01), which Hurl rejects,
	// and Hurl renders '{{' in a quoted string as a template.
	if strings.Contains(query, "{{") || strings.ContainsFunc(query, func(r rune) bool { return !strconv.IsPrint(r) }) {
		return nil, false
	}
	return []string{fmt.Sprintf("jsonpath %q exists", query)}, true
}

// repetitionRe matches the counted repetitions Rust's regex accepts.
var repetitionRe = regexp.MustCompile(`^\{[0-9]+(,[0-9]*)?\}`)

// rustRegexBracesOK reports whether Rust's regex, which Hurl uses, reads
// the pattern Go's RE2 already compiled. Rust rejects what RE2 takes
// literally: an unescaped '{' outside a character class that does not
// open {n}, {n,} or {n,m}, an unescaped '[' inside a class other than a
// POSIX [:name:], and \Q. Braced escapes (\x{..}, \p{..}, \P{..}) are
// skipped whole, as is a ']' opening a class (after an optional '^'),
// which both engines read as a literal.
func rustRegexBracesOK(p string) bool {
	inClass := false
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c == '\\' && i+1 < len(p):
			i++
			switch {
			case p[i] == 'Q':
				return false
			case strings.IndexByte("xpP", p[i]) >= 0 && i+1 < len(p) && p[i+1] == '{':
				end := strings.IndexByte(p[i:], '}')
				if end < 0 {
					return false
				}
				i += end
			}
		case inClass && c == '[':
			end := strings.Index(p[i:], ":]")
			if !strings.HasPrefix(p[i:], "[:") || end < 0 {
				return false
			}
			i += end + 1
		case inClass:
			inClass = c != ']'
		case c == '[':
			inClass = true
			if i+1 < len(p) && p[i+1] == '^' {
				i++
			}
			if i+1 < len(p) && p[i+1] == ']' {
				i++
			}
		case c == '{' && !repetitionRe.MatchString(p[i:]):
			return false
		}
	}
	return true
}

// escapeRegexSlashes escapes the unescaped slashes of a pattern so it
// fits a Hurl /.../ regex literal, and writes each control character as
// the regex escape \x{..}, which matches the same character without
// breaking the assert line.
func escapeRegexSlashes(p string) string {
	var b strings.Builder
	escaped := false
	for _, r := range p {
		switch {
		case unicode.IsControl(r):
			// An escaped control character is that character literally.
			fmt.Fprintf(&b, `\x{%x}`, r)
		case escaped:
			b.WriteString(`\`)
			b.WriteRune(r)
		case r == '\\':
			escaped = true
			continue
		case r == '/':
			b.WriteString(`\/`)
		default:
			b.WriteRune(r)
		}
		escaped = false
	}
	if escaped {
		b.WriteString(`\`)
	}
	return b.String()
}

// hurlAssert renders a translatable condition as one assert line. Strings
// compare case-insensitively and numeric strings are coerced, both as the
// Arazzo spec requires; Hurl's == is case-sensitive and does not coerce,
// hence the regex and toFloat forms. A header value is always a string,
// so its number and boolean equalities are coerced too, and a whole body
// compared to a string is matched as raw text, not parsed as JSON.
func hurlAssert(c expr.Condition) string {
	var query string
	header := c.Subject == expr.SubjectHeader
	switch {
	case c.Subject == expr.SubjectStatus:
		return fmt.Sprintf("status %s %s", c.Op, c.Value)
	case header:
		query = fmt.Sprintf("header %q", c.HeaderName)
	case !c.HasPointer && c.Kind == expr.LiteralString:
		query = "body"
	default:
		path := "$"
		if c.HasPointer {
			path, _ = jsonPointerToJSONPath(c.Pointer)
		}
		query = fmt.Sprintf("jsonpath %q", path)
	}
	switch {
	case c.Kind == expr.LiteralString, header && c.Kind == expr.LiteralBool:
		pred := "matches"
		if c.Op == "!=" {
			pred = "not matches"
		}
		re := strings.ReplaceAll(regexp.QuoteMeta(c.Value), "/", `\/`)
		return fmt.Sprintf("%s %s /(?i)^%s$/", query, pred, re)
	case c.Kind == expr.LiteralNumber && (header || (c.Op != "==" && c.Op != "!=")):
		return fmt.Sprintf("%s toFloat %s %s", query, c.Op, c.Value)
	default:
		return fmt.Sprintf("%s %s %s", query, c.Op, c.Value)
	}
}

// criteriaCounts returns how many success criteria of the request steps
// become checks, out of the total.
func criteriaCounts(steps []model.Step) (checked, total int) {
	for _, s := range steps {
		if s.WorkflowID != "" || s.IsAsync() {
			continue
		}
		for _, c := range s.SuccessCriteria {
			total++
			if _, ok := criterionAsserts(c); ok {
				checked++
			}
		}
	}
	return checked, total
}

// writeCaptures emits the step's outputs as a Hurl [Captures] block.
// Capture variables are namespaced by step id (<stepId>_<outputName>)
// so later steps can resolve them with the same translation that
// $steps.<stepId>.outputs.<outputName> uses inline. An output with no
// Hurl query becomes a comment line, and no block is emitted when
// nothing is left to capture.
func (tr *translator) writeCaptures(b *strings.Builder, stepID string, outs []model.OutputEntry) {
	var lines []string
	for _, o := range outs {
		c, ok := tr.captures[stepID][o.Name]
		if !ok {
			writeComment(b, "unsupported capture (not translated): %s: %s", o.Name, o.Source())
			continue
		}
		lines = append(lines, c.name+": "+c.query)
	}
	// Derived captures serve later #/<json-pointer> sub-accesses on this
	// step's outputs (the pointer is folded into the source jsonpath).
	for _, d := range tr.derivedByStep[stepID] {
		lines = append(lines, d.name+": "+d.query)
	}
	if len(lines) == 0 {
		return
	}
	b.WriteString("[Captures]\n" + strings.Join(lines, "\n") + "\n")
}

// resolveRequestLine returns the HTTP method and full URL for the
// step, or ok=false when its operation reference could not be resolved
// against the configured sources.
func (tr *translator) resolveRequestLine(s model.Step) (op oasresolver.Operation, method, url string, ok bool) {
	op, ok = oasresolver.ResolveStepOperation(s, tr.sources)
	if !ok {
		return oasresolver.Operation{}, "", "", false
	}
	// Always a base-URL variable, never op.BaseURL: requests stay
	// environment-agnostic.
	path := tr.substitutePathParams(op.Path, s.Parameters)
	return op, op.Method, tr.baseFor(s) + path, true
}

// substitutePathParams fills the path template in one pass, so a value
// containing another {placeholder} is never substituted again, and
// percent-encodes the literal parts of each value and of the path key,
// so the key stays one request-line token; an unfilled placeholder stays
// as written.
func (tr *translator) substitutePathParams(path string, params []model.Parameter) string {
	values := make(map[string]string)
	for _, p := range params {
		if _, dup := values[p.Name]; p.In == "path" && !dup {
			values[p.Name] = tr.renderEscaped(p.Value, func(s string) string { return escapeOutsideTemplates(s, neturl.PathEscape) }, "%7B")
		}
	}
	var b strings.Builder
	text := 0
	for _, loc := range pathParamRe.FindAllStringSubmatchIndex(path, -1) {
		value, ok := values[path[loc[2]:loc[3]]]
		if !ok {
			continue
		}
		lit := pathTextEscape(path[text:loc[0]])
		if strings.HasSuffix(lit, "{") && strings.HasPrefix(value, "{") {
			// A literal '{' before an emitted {{var}} would open a template.
			lit = strings.TrimSuffix(lit, "{") + "%7B"
		}
		b.WriteString(lit)
		b.WriteString(value)
		text = loc[1]
	}
	b.WriteString(pathTextEscape(path[text:]))
	return b.String()
}

// pathTextEscape keeps literal path text one request-line token that
// Hurl reads as written: a '\' would start an escape and '{{' a template.
func pathTextEscape(s string) string {
	return markLiteralBraces(strings.ReplaceAll(oasresolver.EscapePath(s), `\`, "%5C"), "%7B")
}

// renderEscaped renders a parameter value through escape, with each
// literal '{' opening '{{' written as lbrace: the value's own '{{' is then
// never a live Hurl template, only the translated expressions are. A
// non-string value is sent as JSON, with no expression translated.
func (tr *translator) renderEscaped(v any, escape func(string) string, lbrace string) string {
	s, ok := v.(string)
	if !ok {
		s = compactValue(v)
	} else if tpl := tr.translateInlineExpr(s); tpl != s {
		return escape(tpl)
	}
	// The sentinel is letters only, so every escape keeps it, and its one
	// 'A' leads it, so two occurrences never overlap; the count check
	// rejects a sentinel the value, a template or an escape spelled out.
	for sentinel := "ArazzoLbrace"; ; sentinel += "x" {
		marked := markLiteralBraces(s, sentinel)
		out := marked
		if ok {
			out, _ = tr.translateEmbedded(marked)
		}
		out = escape(out)
		if !strings.Contains(s, sentinel) && strings.Count(out, sentinel) == strings.Count(marked, sentinel) {
			return strings.ReplaceAll(out, sentinel, lbrace)
		}
	}
}

func (tr *translator) renderValue(v any) string {
	s, ok := v.(string)
	if !ok {
		return compactValue(v)
	}
	if tpl := tr.translateInlineExpr(s); tpl != s {
		return tpl
	}
	out, _ := tr.translateEmbedded(s)
	return out
}

// translateEmbedded replaces every embedded {$expr} whose expression is
// recognised with its Hurl template; unrecognised ones pass through.
func (tr *translator) translateEmbedded(s string) (string, bool) {
	changed := false
	out := expr.EmbeddedRe.ReplaceAllStringFunc(s, func(m string) string {
		expr := m[1 : len(m)-1]
		if tpl := tr.translateInlineExpr(expr); tpl != expr {
			changed = true
			return tpl
		}
		return m
	})
	return out, changed
}

// translateInlineExpr maps an inline runtime expression to a Hurl
// template ($inputs.foo -> {{foo}}, $steps.s.outputs.o -> {{s_o}});
// anything else is returned unchanged so the user can spot it. A step
// output only translates when an earlier step emitted the capture
// (declared, translatable output of a non-workflowId step), so the file
// never references a Hurl variable nothing defines yet. A #/<json-pointer> suffix on a step output
// resolves to the derived capture the pre-scan planned; on an input it
// is declined: Hurl has no render-time sub-access on a variable (member
// access on a structured value is unrenderable and placeholder filters
// are silently ignored, both verified against hurl 8.1.0).
func (tr *translator) translateInlineExpr(s string) string {
	switch e := expr.Parse(s); e.Kind {
	case expr.KindInput:
		v, declared := tr.inputs[e.Name]
		if !declared {
			v = e.Name
		}
		if hurlVarSafe(e.Name) && !e.HasPointer && !slices.Contains(hurlFunctions, v) {
			return "{{" + v + "}}"
		}
		return s
	case expr.KindStepOutput:
		if !tr.emitted[e.Name] {
			return s
		}
		if e.HasPointer {
			if name, ok := tr.derived[strings.TrimSpace(s)]; ok {
				return "{{" + name + "}}"
			}
			return s
		}
		if c, ok := tr.captures[e.Name][e.OutputName]; ok && hurlVarSafe(e.Name) && hurlVarSafe(e.OutputName) {
			return "{{" + c.name + "}}"
		}
		return s
	default:
		return s
	}
}

// hurlVarSafe reports whether an Arazzo name maps to a usable Hurl
// variable. Hurl reads the '.' in {{a.b}} as member access on a variable
// named "a", not as a variable literally named "a.b" (verified against
// hurl 8.1.0), so a dotted name cannot become a Hurl variable. Declining
// it leaves the expression for the inline scan to flag rather than
// emitting a template Hurl would resolve to the wrong variable.
func hurlVarSafe(name string) bool {
	return !strings.ContainsRune(name, '.')
}

// translateCaptureExpr maps an Arazzo output expression to a Hurl
// capture right-hand side. Recognised forms:
//
//	$response.body        ->  jsonpath "$"
//	$response.body#/path  ->  jsonpath "$.path"
//	$statusCode           ->  status
//	$response.header.Name ->  header "Name"
//
// Anything else returns ok=false. A header name must be an RFC 9110
// token, which never needs escaping in a Hurl quoted string.
func translateCaptureExpr(s string) (string, bool) {
	switch e := expr.Parse(s); e.Kind {
	case expr.KindResponseBody:
		if !e.HasPointer {
			return `jsonpath "$"`, true
		}
		if path, ok := jsonPointerToJSONPath(e.Pointer); ok {
			return `jsonpath "` + path + `"`, true
		}
	case expr.KindStatusCode:
		return "status", true
	case expr.KindResponseHeader:
		return `header "` + e.Name + `"`, true
	}
	return "", false
}

// captureQuery maps an output to a Hurl capture query and the runtime
// expression it stands for (empty for a JSONPath Selector Object, which
// has none). Hurl evaluates RFC 9535 JSONPath, so a jsonpath Selector
// Object on the response body is captured as written.
func captureQuery(o model.OutputEntry) (query, src string, ok bool) {
	if e, isExpr := o.RuntimeExpression(); isExpr {
		query, ok = translateCaptureExpr(e)
		return query, e, ok
	}
	sel := strings.TrimSpace(o.Selector)
	if o.SelectorType != "jsonpath" || (o.SelectorVersion != "" && o.SelectorVersion != "rfc9535") ||
		strings.TrimSpace(o.Context) != "$response.body" || !strings.HasPrefix(sel, "$") || !hurlStringSafe(sel) {
		return "", "", false
	}
	return `jsonpath "` + sel + `"`, "", true
}

// hurlStringSafe reports whether s fits a Hurl quoted string as is: no
// quote or backslash to escape, no control character, and no '{{' that
// Hurl would read as a template.
func hurlStringSafe(s string) bool {
	return !strings.ContainsAny(s, `"\`) && !strings.Contains(s, "{{") && !strings.ContainsFunc(s, unicode.IsControl)
}

// jsonPointerToJSONPath converts the body of a JSON Pointer (after
// '#/') to a JSONPath expression rooted at $. Hurl's jsonpath grammar
// offers no escape for quotes or backslashes inside a bracket segment,
// and a control character or '{{' would break the enclosing Hurl string
// or read as a template, so keys containing one are not representable
// and ok=false is returned.
func jsonPointerToJSONPath(ptr string) (string, bool) {
	var b strings.Builder
	b.WriteString("$")
	for _, seg := range strings.Split(ptr, "/") {
		seg = expr.UnescapeJSONPointer(seg)
		switch {
		case isUint(seg):
			fmt.Fprintf(&b, "[%s]", seg)
		case isJSONPathIdent(seg):
			b.WriteString(".")
			b.WriteString(seg)
		case strings.Contains(seg, "'"), !hurlStringSafe(seg):
			return "", false
		default:
			fmt.Fprintf(&b, "['%s']", seg)
		}
	}
	return b.String(), true
}

// isJSONPathIdent reports whether s is safe to emit in JSONPath dot
// notation.
func isJSONPathIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// isUint reports whether s is an RFC 6901 array index: no leading zero,
// which RFC 9535 rejects in an index selector.
func isUint(s string) bool {
	if s == "" || (s[0] == '0' && s != "0") {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
