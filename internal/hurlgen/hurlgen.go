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
// hurl 8.0.1). Unknown forms pass through unchanged.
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
	"encoding/json"
	"fmt"
	"math"
	neturl "net/url"
	"regexp"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/expr"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/payload"
)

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
	var b strings.Builder
	writeHeader(&b, wf, bases)
	tr := newTranslator(wf, sources)
	tr.bases = make(map[string]string, len(bases))
	for _, v := range bases {
		tr.bases[v.Source] = v.Name
	}
	tr.fallbackBase = bases[0].Name
	for i, step := range wf.Steps {
		if i > 0 {
			b.WriteString("\n")
		}
		tr.writeStep(&b, step)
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

// derivedCapture is an extra capture emitted at the step producing an
// output that a later reference sub-accesses with a #/<json-pointer>
// suffix: the pointer is folded into the source jsonpath, because Hurl
// placeholders cannot navigate a structured capture at render time
// (member access and filters on an Object value fail, verified against
// hurl 8.0.1).
type derivedCapture struct {
	name  string
	query string
}

// translator carries the per-Generate state the expression translation
// needs: the loaded sources, the unquoted-input set, the outputs that
// will actually be captured, and the derived captures planned by the
// pre-scan.
type translator struct {
	sources       map[string]*oasresolver.Source
	unquoted      map[string]bool
	captured      map[string]map[string]string // stepID -> output name -> expression
	derived       map[string]string            // trimmed raw expression -> derived capture name
	derivedByStep map[string][]derivedCapture
	bases         map[string]string // source name -> base-URL variable
	fallbackBase  string
}

// newTranslator indexes the outputs that will get a [Captures] entry and
// pre-scans the workflow for $steps output references carrying a
// #/<json-pointer> suffix, planning one derived capture per distinct
// (output, pointer) pair at the producing step.
func newTranslator(wf model.Workflow, sources map[string]*oasresolver.Source) *translator {
	tr := &translator{
		sources:       sources,
		unquoted:      nonStringInputs(wf.Inputs),
		captured:      make(map[string]map[string]string, len(wf.Steps)),
		derived:       make(map[string]string),
		derivedByStep: make(map[string][]derivedCapture),
	}

	// Outputs per step, excluding workflow-invoking and AsyncAPI steps:
	// those emit no request, so their outputs are never captured and references to
	// them must stay visibly untranslated.
	taken := make(map[string]bool)
	for _, step := range wf.Steps {
		if step.WorkflowID != "" || step.IsAsync() {
			continue
		}
		outs := make(map[string]string, len(step.Outputs))
		for _, o := range step.Outputs {
			outs[o.Name] = o.Expression
			taken[step.StepID+"_"+o.Name] = true
		}
		tr.captured[step.StepID] = outs
	}

	for _, step := range wf.Steps {
		if step.WorkflowID != "" || step.IsAsync() {
			continue
		}
		// Match what writeStep serialises: unresolved reusable parameters
		// are dropped there, so their values must not plan captures.
		step.Parameters = model.ResolvedParameters(step.Parameters)
		var effective any
		if step.RequestBody != nil {
			effective, _ = payload.Apply(step.RequestBody.Payload, step.RequestBody.Replacements)
		}
		for _, value := range model.InlineValues(step, effective) {
			for _, ref := range expr.CollectRefs(value) {
				tr.planDerivedCapture(ref, taken)
			}
		}
	}
	return tr
}

// planDerivedCapture registers a derived capture for one referenced
// expression when it is a pointer sub-access on a translatable step
// output; anything else is left for the unsupported-expression scan.
func (tr *translator) planDerivedCapture(ref string, taken map[string]bool) {
	key := strings.TrimSpace(ref)
	if _, done := tr.derived[key]; done {
		return
	}
	e := expr.Parse(ref)
	if e.Kind != expr.KindStepOutput || !e.HasPointer {
		return
	}
	if !hurlVarSafe(e.Name) || !hurlVarSafe(e.OutputName) {
		return
	}
	srcExpr, declared := tr.captured[e.Name][e.OutputName]
	if !declared {
		return
	}
	// Fold the reference pointer into the source capture: only a
	// $response.body output has a JSON document to point into.
	src := expr.Parse(srcExpr)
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
	base := e.Name + "_" + e.OutputName + "_" + sanitizeVar(e.Pointer)
	name := base
	for i := 2; taken[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	taken[name] = true
	tr.derived[key] = name
	tr.derivedByStep[e.Name] = append(tr.derivedByStep[e.Name], derivedCapture{
		name:  name,
		query: `jsonpath "` + path + `"`,
	})
}

// sanitizeVar maps a JSON-pointer body to a Hurl-variable-safe suffix.
func sanitizeVar(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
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

func writeHeader(b *strings.Builder, wf model.Workflow, bases []BaseURLVar) {
	fmt.Fprintf(b, "# Workflow: %s\n", wf.WorkflowID)
	if wf.Summary != "" {
		fmt.Fprintf(b, "# %s\n", wf.Summary)
	}
	if len(bases) == 1 {
		b.WriteString("#\n# Base URL (required): pass via `hurl --variable baseUrl=<endpoint>`\n")
		if bases[0].Default != "" {
			fmt.Fprintf(b, "#   default (OpenAPI servers): %s\n", bases[0].Default)
		}
	} else {
		b.WriteString("#\n# Base URLs (required, one per OpenAPI source): pass via `hurl --variable <name>=<endpoint>`\n")
		for _, v := range bases {
			fmt.Fprintf(b, "#   - %s (source %s)", v.Name, v.Source)
			if v.Default != "" {
				fmt.Fprintf(b, ", default (OpenAPI servers): %s", v.Default)
			}
			b.WriteString("\n")
		}
	}
	if checked, total := criteriaCounts(wf.Steps); total > 0 {
		fmt.Fprintf(b, "#\n# Success criteria: %d of %d checked", checked, total)
		if checked < total {
			b.WriteString("; the others stay `# not checked:` comments")
		}
		b.WriteString("\n")
	}
	if len(wf.Inputs) > 0 {
		b.WriteString("#\n# Inputs (pass via `hurl --variable name=value`):\n")
		dotted := false
		for _, in := range wf.Inputs {
			fmt.Fprintf(b, "#   - %s (%s)\n", in.Name, in.TypeLabel())
			dotted = dotted || strings.ContainsRune(in.Name, '.')
		}
		if dotted {
			b.WriteString("#   note: dotted input names cannot become Hurl variables; their references stay literal\n")
		}
	}
	b.WriteString("\n")
}

func (tr *translator) writeStep(b *strings.Builder, s model.Step) {
	fmt.Fprintf(b, "# Step: %s\n", s.StepID)
	if s.Description != "" {
		for _, line := range strings.Split(strings.TrimSpace(s.Description), "\n") {
			fmt.Fprintf(b, "# %s\n", line)
		}
	}
	for _, n := range s.Notes {
		fmt.Fprintf(b, "# %s\n", n)
	}
	if s.WorkflowID != "" {
		fmt.Fprintf(b, "# not supported: this step invokes workflow %q (workflowId); no request generated\n", s.WorkflowID)
		// Workflow-level parameter defaults reach every step, so only the
		// step's own parameters justify the warning.
		if len(model.OwnParameters(s.Parameters)) > 0 {
			b.WriteString("# warning: parameters are not forwarded to the invoked workflow\n")
		}
		if len(s.Outputs) > 0 {
			fmt.Fprintf(b, "# warning: outputs %s are not captured; later references to them stay unresolved\n", model.OutputNames(s.Outputs))
		}
		return
	}
	if s.IsAsync() {
		fmt.Fprintf(b, "# not supported: %s; no message sent or received, no request generated\n", s.AsyncKind())
		if len(s.Outputs) > 0 {
			fmt.Fprintf(b, "# warning: outputs %s are not captured; later references to them stay unresolved\n", model.OutputNames(s.Outputs))
		}
		return
	}

	for _, p := range s.Parameters {
		if p.Reference != "" {
			fmt.Fprintf(b, "# unresolved component reference (parameter dropped): %s\n", p.Reference)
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
		effective, unresolved = payload.Apply(s.RequestBody.Payload, s.RequestBody.Replacements)
	}
	for _, e := range expr.UnsupportedInline(model.InlineValues(s, effective), tr.translateInlineExpr) {
		fmt.Fprintf(b, "# unsupported expression (not translated): %s\n", e)
	}

	op, method, url, ok := tr.resolveRequestLine(s)
	if !ok {
		method = "GET"
		if s.OperationPath != "" {
			fmt.Fprintf(b, "# unresolved operationPath: %s\n", s.OperationPath)
			// The raw reference carries JSON-pointer escapes and braces, so
			// the placeholder URL names the step instead; escaping keeps the
			// request line one URL token whatever the stepId contains.
			url = tr.baseFor(s) + "/__unresolved__/" + neturl.PathEscape(s.StepID)
		} else {
			fmt.Fprintf(b, "# unresolved operationId: %s\n", s.OperationID)
			url = tr.baseFor(s) + "/__unresolved__/" + s.OperationID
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
	if ctKnown && !hasHeaderParam(s.Parameters, "content-type") {
		fmt.Fprintf(b, "Content-Type: %s\n", ct)
	}
	writeRetry(b, s)
	tr.writeQuery(b, s.Parameters)
	tr.writeCookies(b, s.Parameters)
	tr.writeBody(b, s.RequestBody, effective, unresolved, ct, ctKnown)

	writeResponse(b, s.SuccessCriteria)
	tr.writeCaptures(b, s.StepID, s.Outputs)
}

func (tr *translator) writeHeaders(b *strings.Builder, params []model.Parameter) {
	for _, p := range params {
		if p.In != "header" {
			continue
		}
		fmt.Fprintf(b, "%s: %s\n", p.Name, tr.renderValue(p.Value))
	}
}

func (tr *translator) writeQuery(b *strings.Builder, params []model.Parameter) {
	first := true
	for _, p := range params {
		if p.In != "query" {
			continue
		}
		if first {
			b.WriteString("[QueryStringParams]\n")
			first = false
		}
		fmt.Fprintf(b, "%s: %s\n", p.Name, tr.renderValue(p.Value))
	}
}

func (tr *translator) writeCookies(b *strings.Builder, params []model.Parameter) {
	first := true
	for _, p := range params {
		if p.In != "cookie" {
			continue
		}
		if first {
			b.WriteString("[Cookies]\n")
			first = false
		}
		fmt.Fprintf(b, "%s: %s\n", p.Name, tr.renderValue(p.Value))
	}
}

// querystringValue returns the rendered value of the querystring
// parameter, the spec's whole-query-string location, or "".
func (tr *translator) querystringValue(params []model.Parameter) string {
	for _, p := range params {
		if p.In == "querystring" {
			return tr.renderValue(p.Value)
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
		fmt.Fprintf(b, "# requestBody content-type: %s\n", ct)
	} else {
		b.WriteString("# requestBody content-type: unknown (omitted by Arazzo; the operation declares none or several non-JSON types)\n")
	}
	for _, r := range body.Replacements {
		fmt.Fprintf(b, "# replacement: %s = %s\n", r.Target, compactValue(r.Value))
	}
	for _, u := range unresolved {
		fmt.Fprintf(b, "# warning: replacement target %q did not resolve in the payload\n", u)
	}
	text, bracesEscaped := tr.serialiseBody(effective, ct)
	if !bracesEscaped && payloadHasLiteralBraces(effective) {
		b.WriteString("# warning: literal '{{' in the body is interpreted by Hurl templating at run time\n")
	}
	fmt.Fprintf(b, "```\n%s\n```\n", text)
}

// compactValue renders a replacement value for a comment: JSON when it
// marshals (so objects, arrays and quoted strings read naturally),
// otherwise Go's default formatting.
func compactValue(v any) string {
	if raw, err := json.Marshal(v); err == nil {
		return string(raw)
	}
	return fmt.Sprintf("%v", v)
}

// hasHeaderParam reports whether the step already declares a header
// parameter with this name (case-insensitive), so a derived Content-Type
// never duplicates an explicit one.
func hasHeaderParam(params []model.Parameter, name string) bool {
	for _, p := range params {
		if p.In == "header" && strings.EqualFold(p.Name, name) {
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
// body block, with runtime expressions translated to Hurl templates.
// bracesEscaped reports whether literal '{{' were escaped, which only a
// structured JSON body allows.
func (tr *translator) serialiseBody(payload any, ct string) (text string, bracesEscaped bool) {
	if s, ok := payload.(string); ok {
		return tr.renderValue(s), false
	}
	if strings.Contains(ct, "json") {
		if out, err := tr.jsonBodyWithTemplates(payload); err == nil {
			return out, true
		}
	}
	return fmt.Sprintf("%v", tr.translateBodyExprs(payload)), false
}

// jsonBodyWithTemplates marshals the payload with expressions swapped
// for sentinels absent from the payload itself, so a literal string can
// never be mistaken for a template.
func (tr *translator) jsonBodyWithTemplates(payload any) (string, error) {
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
	raw, err := json.MarshalIndent(swapped, "", "  ")
	if err != nil {
		return "", err
	}
	out := string(raw)
	for i, repl := range repls {
		out = strings.Replace(out, fmt.Sprintf("%q", fmt.Sprintf("%s%d__", base, i)), repl, 1)
	}
	// A literal '{' opening '{{' becomes the JSON escape \u007b: Hurl
	// sends the text as is, so it no longer reads as a template, and the
	// server decodes the same string.
	return strings.ReplaceAll(out, base+"lbrace__", `\u007b`), nil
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
func writeResponse(b *strings.Builder, crits []model.SuccessCriterion) {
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
			asserts = []string{"# not checked: " + c.Describe()}
		}
		lines = append(lines, asserts...)
	}
	fmt.Fprintf(b, "\nHTTP %s\n", status)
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
	if !ok || limit == 0 {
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
		fmt.Fprintf(b, "# retry approximated: Hurl retries on any failed assert, Arazzo only when %s\n", strings.Join(conds, " and "))
	}
	fmt.Fprintf(b, "[Options]\nretry: %d\nretry-interval: %d\n", limit, int(math.Round(a.RetryAfter*1000)))
}

// statusEquality reports the code of a criterion that is exactly one
// `$statusCode == N`, the form Hurl expresses as the status line.
func statusEquality(c model.SuccessCriterion) (string, bool) {
	if !c.IsSimple() {
		return "", false
	}
	cond, ok := expr.ParseCondition(c.Condition)
	if !ok || cond.Subject != expr.SubjectStatus || cond.Op != "==" || !translatable(cond) {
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
	case cond.Subject == expr.SubjectBody && cond.Pointer != "":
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
	if strings.Contains(c.Condition, "{$") {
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
	case subj.Pointer == "":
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
	return []string{fmt.Sprintf("jsonpath %q exists", query)}, true
}

// escapeRegexSlashes escapes the unescaped slashes of a pattern so it
// fits a Hurl /.../ regex literal.
func escapeRegexSlashes(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		switch {
		case p[i] == '\\' && i+1 < len(p):
			b.WriteString(p[i : i+2])
			i++
		case p[i] == '/':
			b.WriteString(`\/`)
		default:
			b.WriteByte(p[i])
		}
	}
	return b.String()
}

// hurlAssert renders a translatable condition as one assert line. Strings
// compare case-insensitively and numeric strings are coerced for ordering
// operators, both as the Arazzo spec requires; Hurl's == is
// case-sensitive and does not coerce, hence the regex and toFloat forms.
func hurlAssert(c expr.Condition) string {
	var query string
	switch c.Subject {
	case expr.SubjectStatus:
		return fmt.Sprintf("status %s %s", c.Op, c.Value)
	case expr.SubjectHeader:
		query = fmt.Sprintf("header %q", c.HeaderName)
	default:
		path := "$"
		if c.Pointer != "" {
			path, _ = jsonPointerToJSONPath(c.Pointer)
		}
		query = fmt.Sprintf("jsonpath %q", path)
	}
	switch {
	case c.Kind == expr.LiteralString:
		pred := "matches"
		if c.Op == "!=" {
			pred = "not matches"
		}
		re := strings.ReplaceAll(regexp.QuoteMeta(c.Value), "/", `\/`)
		return fmt.Sprintf("%s %s /(?i)^%s$/", query, pred, re)
	case c.Kind == expr.LiteralNumber && c.Op != "==" && c.Op != "!=":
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
// $steps.<stepId>.outputs.<outputName> uses inline.
func (tr *translator) writeCaptures(b *strings.Builder, stepID string, outs []model.OutputEntry) {
	derived := tr.derivedByStep[stepID]
	if len(outs) == 0 && len(derived) == 0 {
		return
	}
	b.WriteString("[Captures]\n")
	for _, o := range outs {
		fmt.Fprintf(b, "%s_%s: %s\n", stepID, o.Name, translateCaptureExpr(o.Expression))
	}
	// Derived captures serve later #/<json-pointer> sub-accesses on this
	// step's outputs (the pointer is folded into the source jsonpath).
	for _, d := range derived {
		fmt.Fprintf(b, "%s: %s\n", d.name, d.query)
	}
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

func (tr *translator) substitutePathParams(path string, params []model.Parameter) string {
	for _, p := range params {
		if p.In != "path" {
			continue
		}
		placeholder := "{" + p.Name + "}"
		path = strings.ReplaceAll(path, placeholder, tr.renderValue(p.Value))
	}
	return path
}

func (tr *translator) renderValue(v any) string {
	s, ok := v.(string)
	if !ok {
		return fmt.Sprintf("%v", v)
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
// output only translates when its step will emit the capture (declared
// output of a non-workflowId step), so the file never references a Hurl
// variable nothing defines. A #/<json-pointer> suffix on a step output
// resolves to the derived capture the pre-scan planned; on an input it
// is declined: Hurl has no render-time sub-access on a variable (member
// access on a structured value is unrenderable and placeholder filters
// are silently ignored, both verified against hurl 8.0.1).
func (tr *translator) translateInlineExpr(s string) string {
	switch e := expr.Parse(s); e.Kind {
	case expr.KindInput:
		if hurlVarSafe(e.Name) && !e.HasPointer {
			return "{{" + e.Name + "}}"
		}
		return s
	case expr.KindStepOutput:
		if e.HasPointer {
			if name, ok := tr.derived[strings.TrimSpace(s)]; ok {
				return "{{" + name + "}}"
			}
			return s
		}
		if _, ok := tr.captured[e.Name][e.OutputName]; !ok {
			return s
		}
		if hurlVarSafe(e.Name) && hurlVarSafe(e.OutputName) {
			return "{{" + e.Name + "_" + e.OutputName + "}}"
		}
		return s
	default:
		return s
	}
}

// hurlVarSafe reports whether an Arazzo name maps to a usable Hurl
// variable. Hurl reads the '.' in {{a.b}} as member access on a variable
// named "a", not as a variable literally named "a.b" (verified against
// hurl 8.0.1), so a dotted name cannot become a Hurl variable. Declining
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
//
// Anything else is returned as a Hurl comment so the user spots that
// the capture was not understood.
func translateCaptureExpr(s string) string {
	switch e := expr.Parse(s); e.Kind {
	case expr.KindResponseBody:
		if !e.HasPointer {
			return `jsonpath "$"`
		}
		if path, ok := jsonPointerToJSONPath(e.Pointer); ok {
			return `jsonpath "` + path + `"`
		}
		return "# unsupported: " + s
	case expr.KindStatusCode:
		return "status"
	default:
		return "# unsupported: " + s
	}
}

// jsonPointerToJSONPath converts the body of a JSON Pointer (after
// '#/') to a JSONPath expression rooted at $. Hurl's jsonpath grammar
// offers no escape for quotes or backslashes inside a bracket segment,
// so keys containing one are not representable and ok=false is
// returned.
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
		case strings.ContainsAny(seg, `'"\`):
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

func isUint(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
