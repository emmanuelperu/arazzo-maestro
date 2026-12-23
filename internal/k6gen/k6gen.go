// Package k6gen renders an Arazzo workflow as a k6 performance test
// script (.k6.js).
//
// Mapping:
//
//	step                      -> one http.request(...) call
//	step.outputs              -> const captures from the response
//	step.successCriteria      -> check() entries (simple conditions on
//	                             status, body and headers against a
//	                             literal, joined by &&, and regex
//	                             criteria; others stay comments)
//	parameters in=header      -> the request headers object
//	parameters in=query       -> the request URL query string
//	parameters in=path        -> substituted into the request URL
//	parameters in=cookie      -> the request cookies object
//	parameters in=querystring -> appended to the request URL
//	onFailure retry on itself -> a polling loop around the request
//
// Operation resolution goes through the oasresolver package, exactly as
// the e2e generator does: callers pass a map of source-description name
// to *oasresolver.Source. Short operationId forms ("listUsers") resolve
// when exactly one source is configured; the qualified form
// ("$sourceDescriptions.<name>.<id>") works with any number of sources,
// and operationPath references resolve their JSON pointer against the
// named source. Unresolvable steps emit a placeholder URL and a comment
// naming the reference so the script stays valid JavaScript a human can
// patch. Steps that invoke another workflow (workflowId) emit an
// explicit not-supported comment and no request: a nested workflow is
// not one HTTP call, and a placeholder request would fail against the
// real endpoint.
//
// Arazzo runtime expressions are translated to JavaScript identifiers:
// $inputs.foo becomes the foo constant (read from __ENV), and
// $steps.s.outputs.o becomes the s_o capture from an earlier step; the
// spec's embedded {$expr} form becomes a template literal. Identifiers
// are assigned at declaration time (inputs first, then each step's
// captures) in one table; sanitisation collisions get a numeric suffix,
// and references translate by exact Arazzo name, so a name that is never
// declared stays visibly untranslated instead of silently reading
// another name that sanitises to the same identifier.
//
// The host is never hard-coded: every request is prefixed with the
// BASE_URL constant, read from `__ENV.BASE_URL` so the same script runs
// against any environment via `k6 run -e BASE_URL=<endpoint>`. The
// OpenAPI `servers:` URL, when present, is the documented default. A
// workflow calling several OpenAPI sources gets one BASE_URL_<source>
// constant per source instead, so each API can live on its own host.
//
// A step whose check() fails ends the iteration, as Arazzo's default
// onFailure behaviour is to break and return; so does a translated output
// missing from the response, through its own check. The checks threshold
// defaults to rate==1 so a failed criterion or output fails the run.
//
// The load profile (virtual users, duration) and other thresholds are not
// part of Arazzo; they are supplied by the caller through Options and
// written into the k6 `options` export.
package k6gen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"mime"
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

// Options carries the load profile and thresholds that Arazzo does not
// describe. Thresholds maps a k6 metric name to its list of threshold
// expressions, e.g. {"http_req_duration": {"p(95)<500"}}. Without a
// "checks" entry, the script requires every check to pass (rate==1).
type Options struct {
	VUs        int
	Duration   string
	Thresholds map[string][]string
}

// MinVersion is the oldest k6 release the generated scripts are tested with.
const MinVersion = "2.4.0"

// Generate renders the workflow as a k6 script.
//
// sources is keyed by Arazzo sourceDescription name; the caller is
// expected to have loaded each one via oasresolver.Load. A nil or empty
// map is accepted, in which case every step is rendered with an
// unresolved placeholder.
func Generate(wf model.Workflow, sources map[string]*oasresolver.Source, opts Options) (string, error) {
	wf = oasresolver.WithCredentials(wf, sources)
	bases, err := baseURLConsts(wf, sources)
	if err != nil {
		return "", err
	}
	reserved := make([]string, len(bases))
	bySource := make(map[string]string, len(bases))
	for i, c := range bases {
		reserved[i] = c.name
		bySource[c.source] = c.name
	}
	baseFor := func(s model.Step) string {
		if name, ok := oasresolver.StepSource(s, sources); ok {
			if c, ok := bySource[name]; ok {
				return "${" + c + "}"
			}
		}
		return "${" + bases[0].name + "}"
	}
	// Base URL constants cover every source of the workflow, including
	// steps off the success path, so they do not depend on the branching.
	path := wf.SuccessPath()
	wf.Steps = path.Steps
	ids := declareInputs(wf.Inputs, reserved...)
	var b strings.Builder
	writeHeader(&b, wf, bases, path)
	writeImports(&b, anyRetryLoop(wf.Steps))
	for _, c := range bases {
		fmt.Fprintf(&b, "const %s = __ENV.%s || %s;\n", c.name, c.name, jsString(c.def))
	}
	b.WriteString("\n")
	writeInputs(&b, wf.Inputs, ids, subAccessedInputs(wf, ids))
	writeHelpers(&b, checkPredicates(wf.Steps)+"\n"+captureReads(wf.Steps))
	writeOptions(&b, opts)
	writeDefaultFunc(&b, wf, sources, ids, baseFor)
	return b.String(), nil
}

// baseURLConst is a constant a script reads a host from, overridable by
// the environment variable of the same name.
type baseURLConst struct {
	name, source, def string
}

// baseURLConsts returns the single BASE_URL when the requests target at
// most one source, else one BASE_URL_<source> per source, so each API
// can run on its own host.
func baseURLConsts(wf model.Workflow, sources map[string]*oasresolver.Source) ([]baseURLConst, error) {
	srcs := oasresolver.WorkflowSources(wf, sources)
	if len(srcs) <= 1 {
		return []baseURLConst{{name: "BASE_URL", def: oasresolver.DefaultBaseURL(wf, sources)}}, nil
	}
	out := make([]baseURLConst, 0, len(srcs))
	owner := map[string]string{}
	for _, src := range srcs {
		name := "BASE_URL_" + jsIdent(src.Name)
		if other, taken := owner[name]; taken {
			return nil, fmt.Errorf("sources %q and %q both map to the k6 constant %s; rename one", other, src.Name, name)
		}
		owner[name] = src.Name
		out = append(out, baseURLConst{name: name, source: src.Name, def: src.Default})
	}
	return out, nil
}

func writeHeader(b *strings.Builder, wf model.Workflow, bases []baseURLConst, path model.SuccessPath) {
	fmt.Fprintf(b, "// Workflow: %s\n", commentText("", wf.WorkflowID))
	if wf.Summary != "" {
		fmt.Fprintf(b, "// %s\n", commentText("", wf.Summary))
	}
	b.WriteString("//\n// k6 performance test generated from an Arazzo workflow.\n// Requires k6 " + MinVersion + " or later.\n")
	if len(bases) == 1 {
		b.WriteString("// Base URL: override with `k6 run -e BASE_URL=<endpoint> <file>`.\n")
		if bases[0].def != "" {
			fmt.Fprintf(b, "//   default (OpenAPI servers): %s\n", commentText("", bases[0].def))
		}
	} else {
		b.WriteString("// Base URLs, one per OpenAPI source: override each with `k6 run -e <name>=<endpoint> <file>`.\n")
		for _, c := range bases {
			fmt.Fprintf(b, "//   - %s (source %s)", c.name, commentText("", c.source))
			if c.def != "" {
				fmt.Fprintf(b, ", default (OpenAPI servers): %s", commentText("", c.def))
			}
			b.WriteString("\n")
		}
	}
	if checked, total := criteriaCounts(wf.Steps); total > 0 {
		fmt.Fprintf(b, "//\n// Success criteria: %d of %d checked", checked, total)
		if checked < total {
			b.WriteString("; the others stay `// not checked:` comments")
		}
		b.WriteString("\n")
	}
	if len(path.Warnings)+len(path.Skipped) > 0 {
		b.WriteString("//\n")
	}
	for _, w := range path.Warnings {
		fmt.Fprintf(b, "// warning: %s\n", commentText("", w))
	}
	for _, s := range path.Skipped {
		fmt.Fprintf(b, "// not generated: %s\n", commentText("", s))
	}
	if len(wf.Inputs) > 0 {
		b.WriteString("//\n// Inputs: override each with `-e <name>=<value>`.\n")
		for _, in := range wf.Inputs {
			fmt.Fprintf(b, "//   - %s (%s)\n", commentText("", in.Name), commentText("", in.TypeLabel()))
		}
	}
	b.WriteString("\n")
}

func writeImports(b *strings.Builder, sleep bool) {
	b.WriteString("import http from 'k6/http';\n")
	if sleep {
		b.WriteString("import { check, sleep } from 'k6';\n\n")
		return
	}
	b.WriteString("import { check } from 'k6';\n\n")
}

// identTable assigns each declarable Arazzo name (workflow input, step
// output capture) its JS identifier. Declarations claim identifiers in
// document order; a sanitisation collision (e.g. "user.name" after
// "user_name") gets a numeric suffix so every input keeps its own
// constant and environment variable. References translate through the
// table by exact Arazzo name: a name that is never declared stays
// visibly untranslated instead of silently reading another name that
// sanitises to the same identifier.
type identTable struct {
	exprs map[string]string // canonical expression -> declared identifier
	taken map[string]bool
}

func newIdentTable() *identTable {
	taken := make(map[string]bool, len(jsReserved)+len(scriptIdents))
	for _, id := range jsReserved {
		taken[id] = true
	}
	for _, id := range scriptIdents {
		taken[id] = true
	}
	return &identTable{exprs: make(map[string]string), taken: taken}
}

// scriptIdents are the names a generated script declares or reads
// itself: imports, helpers, the options export, the polling loop counter,
// the JS globals the helpers and requests call.
var scriptIdents = []string{
	"http", "check", "sleep", "options", "__ENV", "BASE_URL", "attempt",
	"asJson", "bodyAt", "headerOf", "sameText", "asNumber", "matchesRe",
	"JSON", "Number", "Object", "String", "RegExp", "encodeURIComponent",
}

// jsReserved are the ECMAScript reserved words and literals no binding
// may use (the strict-mode set, since k6 scripts are ES modules).
var jsReserved = []string{
	"await", "break", "case", "catch", "class", "const", "continue", "debugger",
	"default", "delete", "do", "else", "enum", "export", "extends", "false",
	"finally", "for", "function", "if", "implements", "import", "in",
	"instanceof", "interface", "let", "new", "null", "package", "private",
	"protected", "public", "return", "static", "super", "switch", "this",
	"throw", "true", "try", "typeof", "var", "void", "while", "with", "yield",
	"arguments", "eval", "undefined", "NaN", "Infinity",
}

// declare assigns key its sanitised identifier, suffixing a counter when
// an earlier declaration already took it, and returns the identifier.
func (t *identTable) declare(key, base string) string {
	ident := base
	for n := 2; t.taken[ident]; n++ {
		ident = fmt.Sprintf("%s_%d", base, n)
	}
	t.taken[ident] = true
	t.exprs[key] = ident
	return ident
}

func (t *identTable) lookup(key string) (string, bool) {
	ident, ok := t.exprs[key]
	return ident, ok
}

func inputKey(name string) string { return "$inputs." + name }

func stepOutputKey(stepID, output string) string {
	return "$steps." + stepID + ".outputs." + output
}

// declareInputs registers every workflow input, in declaration order, so
// the input constants and their references agree on the identifiers.
func declareInputs(inputs []model.InputProperty, reserved ...string) *identTable {
	t := newIdentTable()
	for _, r := range reserved {
		t.taken[r] = true
	}
	for _, in := range inputs {
		t.declare(inputKey(in.Name), jsIdent(in.Name))
	}
	return t
}

// writeInputs declares one constant per workflow input, read from the
// matching environment variable with the Arazzo default (or empty
// string) as fallback. When some reference sub-accesses an input with a
// #/<json-pointer> suffix, the asJson helper is emitted: parsing happens
// per reference, so a whole-value use of the same input keeps its plain
// string.
func writeInputs(b *strings.Builder, inputs []model.InputProperty, ids *identTable, subAccessed bool) {
	if subAccessed {
		b.WriteString("// asJson parses string values so #/<json-pointer> sub-accesses can navigate them.\n")
		b.WriteString("function asJson(v) { return typeof v === \"string\" ? JSON.parse(v) : v; }\n\n")
	}
	if len(inputs) == 0 {
		return
	}
	for _, in := range inputs {
		ident, _ := ids.lookup(inputKey(in.Name))
		if ident != jsIdent(in.Name) {
			fmt.Fprintf(b, "// input %s: identifier %s was already taken, declared as %s\n", jsString(in.Name), jsIdent(in.Name), ident)
		}
		fmt.Fprintf(b, "const %s = %s;\n", ident, envInput(in))
	}
	b.WriteString("\n")
}

// envInput reads an input from __ENV, whose values are always strings:
// typed inputs are coerced, and ?? keeps an explicit empty override.
func envInput(in model.InputProperty) string {
	env, def := "__ENV["+jsString(in.Name)+"]", jsDefault(in.Default)
	switch in.Type {
	case "integer", "number":
		return fmt.Sprintf("%s === undefined ? %s : Number(%s)", env, def, env)
	case "boolean":
		return fmt.Sprintf(`%s === undefined ? %s : %s === "true"`, env, def, env)
	}
	return env + " ?? " + def
}

// subAccessedInputs reports whether any reference sub-accesses a declared
// input with a #/<json-pointer> suffix, scanning the same
// post-replacement values the steps serialise.
func subAccessedInputs(wf model.Workflow, ids *identTable) bool {
	for _, step := range wf.Steps {
		if step.WorkflowID != "" || step.IsAsync() {
			continue
		}
		step.Parameters = model.ResolvedParameters(step.Parameters)
		var effective any
		if step.RequestBody != nil {
			effective, _ = payload.ApplyDecoded(step.RequestBody.Payload, step.RequestBody.Replacements)
		}
		for _, value := range model.InlineValues(step, effective) {
			for _, ref := range expr.CollectRefs(value) {
				e := expr.Parse(ref)
				if e.Kind != expr.KindInput || !e.HasPointer {
					continue
				}
				if _, declared := ids.lookup(inputKey(e.Name)); declared {
					return true
				}
			}
		}
	}
	return false
}

func writeOptions(b *strings.Builder, opts Options) {
	b.WriteString("export const options = {\n")
	fmt.Fprintf(b, "  vus: %d,\n", opts.VUs)
	fmt.Fprintf(b, "  duration: %s,\n", jsString(opts.Duration))
	thresholds := map[string][]string{"checks": {"rate==1"}}
	maps.Copy(thresholds, opts.Thresholds)
	b.WriteString("  thresholds: {\n")
	// Sort metrics so the output is deterministic regardless of map
	// iteration order.
	for _, m := range slices.Sorted(maps.Keys(thresholds)) {
		exprs := make([]string, 0, len(thresholds[m]))
		for _, e := range thresholds[m] {
			exprs = append(exprs, jsString(e))
		}
		fmt.Fprintf(b, "    %s: [%s],\n", jsString(m), strings.Join(exprs, ", "))
	}
	b.WriteString("  },\n")
	b.WriteString("};\n\n")
}

func writeDefaultFunc(b *strings.Builder, wf model.Workflow, sources map[string]*oasresolver.Source, ids *identTable, baseFor func(model.Step) string) {
	b.WriteString("export default function () {\n")
	labels := map[string]int{}
	for i, step := range wf.Steps {
		if i > 0 {
			b.WriteString("\n")
		}
		writeStep(b, step, sources, ids, baseFor, labels)
	}
	b.WriteString("}\n")
}

// writeStep renders one step; labels holds every check label already
// emitted in the script, so no two checks share a name.
func writeStep(b *strings.Builder, s model.Step, sources map[string]*oasresolver.Source, ids *identTable, baseFor func(model.Step) string, labels map[string]int) {
	fmt.Fprintf(b, "  // Step: %s\n", commentText("  ", s.StepID))
	if s.Description != "" {
		fmt.Fprintf(b, "  // %s\n", commentText("  ", strings.TrimSpace(s.Description)))
	}
	for _, n := range s.Notes {
		fmt.Fprintf(b, "  // %s\n", commentText("  ", n))
	}
	if s.WorkflowID != "" {
		fmt.Fprintf(b, "  // not supported: this step invokes workflow %q (workflowId); no request generated\n", s.WorkflowID)
		// Workflow-level parameter defaults reach every step, so only the
		// step's own parameters justify the warning.
		if len(model.OwnParameters(s.Parameters)) > 0 {
			b.WriteString("  // warning: parameters are not forwarded to the invoked workflow\n")
		}
		if len(s.Outputs) > 0 {
			fmt.Fprintf(b, "  // warning: outputs %s are not captured; later references to them stay unresolved\n", commentText("  ", model.OutputNames(s.Outputs)))
		}
		return
	}
	if s.IsAsync() {
		fmt.Fprintf(b, "  // not supported: %s; no message sent or received, no request generated\n", commentText("  ", s.AsyncKind()))
		if len(s.Outputs) > 0 {
			fmt.Fprintf(b, "  // warning: outputs %s are not captured; later references to them stay unresolved\n", commentText("  ", model.OutputNames(s.Outputs)))
		}
		return
	}

	for _, p := range s.Parameters {
		if p.Reference != "" {
			fmt.Fprintf(b, "  // unresolved component reference (parameter dropped): %s\n", commentText("  ", p.Reference))
		}
	}
	// s is a copy: dropping unresolved entries here, before the scan,
	// keeps the unsupported-expression comments and every writer below
	// (headers, query, path, cookies, body) consistent with the
	// dropped-comment above.
	s.Parameters = model.ResolvedParameters(s.Parameters)

	// Apply payload replacements once, up front: the unsupported-expression
	// scan and the serialised body must agree on the same payload.
	var effective any
	var unresolved []string
	if s.RequestBody != nil {
		effective, unresolved = payload.ApplyDecoded(s.RequestBody.Payload, s.RequestBody.Replacements)
	}
	translate := func(r string) string { return translateInlineExpr(r, ids) }
	for _, e := range expr.UnsupportedInline(model.InlineValues(s, effective), translate) {
		fmt.Fprintf(b, "  // unsupported expression (not translated): %s\n", commentText("  ", e))
	}

	op, method, path, ok := resolveRequestLine(s, sources, ids)
	url := baseFor(s) + path
	if !ok {
		method = "GET"
		if s.OperationPath != "" {
			fmt.Fprintf(b, "  // unresolved operationPath: %s\n", commentText("  ", s.OperationPath))
			// The raw reference carries JSON-pointer escapes and braces, so
			// the placeholder URL names the step instead; escaping keeps the
			// stepId from breaking the backtick URL literal.
			url = baseFor(s) + "/__unresolved__/" + neturl.PathEscape(s.StepID)
		} else {
			fmt.Fprintf(b, "  // unresolved operationId: %s\n", commentText("  ", s.OperationID))
			url = baseFor(s) + "/__unresolved__/" + jsTemplateEscaper.Replace(s.OperationID)
		}
	}
	url += queryString(s.Parameters, ids)
	if qs := querystringValue(s.Parameters, ids); qs != "" {
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		url += sep + qs
	}

	// Effective content type: explicit Arazzo value, else the targeted
	// operation's declared type. k6 sends a string body as text/plain by
	// default, so a JSON body needs the header set explicitly.
	ct, ctKnown := "", false
	if s.RequestBody != nil {
		ct, ctKnown = oasresolver.EffectiveContentType(s.RequestBody.ContentType, op.RequestContentTypes())
	}

	resVar := ids.declare("$step-res."+s.StepID, jsIdent(s.StepID)+"Res")
	bodyArg := writeBody(b, s.StepID, s.RequestBody, effective, unresolved, ct, ctKnown, ids)
	reqParams := "{ headers: " + headersObject(b, s.Parameters, ct, ctKnown, ids)
	if c := cookiesObject(s.Parameters, ids); c != "" {
		reqParams += ", cookies: " + c
	}
	reqParams += " }"
	request := fmt.Sprintf("http.request('%s', `%s`, %s, %s)", method, url, bodyArg, reqParams)
	entries, unchecked := checkEntries(s.StepID, s.SuccessCriteria, labels)
	if a, limit, ok := s.SelfRetry(); ok && limit > 0 {
		if len(entries) > 0 {
			checksVar := ids.declare("$step-checks."+s.StepID, jsIdent(s.StepID)+"Checks")
			writeRetryLoop(b, resVar, checksVar, request, a, limit, entries, unchecked)
			writeCaptures(b, resVar, s.StepID, s.Outputs, ids, labels)
			return
		}
		fmt.Fprintf(b, "  // not retried: onFailure %q, no success criterion is checked\n", a.Name)
	}
	fmt.Fprintf(b, "  const %s = %s;\n", resVar, request)
	writeUnchecked(b, unchecked)
	if len(entries) > 0 {
		fmt.Fprintf(b, "  if (!check(%s, {\n%s  })) return;\n", resVar, strings.Join(entries, ""))
	}
	writeCaptures(b, resVar, s.StepID, s.Outputs, ids, labels)
}

// writeRetryLoop polls the request until its checks pass, the retry's
// own criteria stop holding, or the limit is reached. Only the last
// response is checked, so intermediate attempts do not skew the rate.
func writeRetryLoop(b *strings.Builder, resVar, checksVar, request string, a model.FailureAction, limit int, entries, unchecked []string) {
	fmt.Fprintf(b, "  const %s = {\n%s  };\n", checksVar, strings.Join(entries, ""))
	stop := fmt.Sprintf("Object.values(%s).every((f) => f(%s))", checksVar, resVar)
	if len(a.Criteria) > 0 {
		var preds, conds []string
		for _, c := range a.Criteria {
			conds = append(conds, c.Describe())
			if pred, ok := criterionPredicate(c); ok {
				preds = append(preds, pred)
			}
		}
		if len(preds) == len(a.Criteria) {
			stop += fmt.Sprintf(" || !((r) => %s)(%s)", strings.Join(preds, " && "), resVar)
		} else {
			fmt.Fprintf(b, "  // retry approximated: retries on any failed check, Arazzo only when %s\n", commentText("  ", strings.Join(conds, " and ")))
		}
	}
	fmt.Fprintf(b, "  let %s;\n", resVar)
	fmt.Fprintf(b, "  for (let attempt = 0; ; attempt++) {\n")
	fmt.Fprintf(b, "    %s = %s;\n", resVar, request)
	fmt.Fprintf(b, "    if (attempt === %d || %s) break;\n", limit, stop)
	wait := a.RetryAfter
	if math.IsInf(wait, 0) || math.IsNaN(wait) {
		wait = 0
	}
	fmt.Fprintf(b, "    sleep(%s);\n", strconv.FormatFloat(wait, 'f', -1, 64))
	b.WriteString("  }\n")
	writeUnchecked(b, unchecked)
	fmt.Fprintf(b, "  if (!check(%s, %s)) return;\n", resVar, checksVar)
}

// anyRetryLoop reports whether a step polls, which needs k6's sleep.
func anyRetryLoop(steps []model.Step) bool {
	for _, s := range steps {
		if s.WorkflowID != "" || s.IsAsync() {
			continue
		}
		if _, limit, ok := s.SelfRetry(); ok && limit > 0 {
			if entries, _ := checkEntries(s.StepID, s.SuccessCriteria, map[string]int{}); len(entries) > 0 {
				return true
			}
		}
	}
	return false
}

// writeBody declares the request body constant when the step has one and
// returns the argument to pass as the http.request body (the constant
// name for a raw string, JSON.stringify(...) for a structured payload,
// or "null" when there is no body). Runtime expressions inside the
// payload are translated to the JS identifiers holding their values.
func writeBody(b *strings.Builder, stepID string, body *model.RequestBody, effective any, unresolved []string, ct string, ctKnown bool, ids *identTable) string {
	if body == nil {
		return "null"
	}
	if ctKnown {
		fmt.Fprintf(b, "  // requestBody content-type: %s\n", commentText("  ", ct))
	} else {
		b.WriteString("  // requestBody content-type: unknown (omitted by Arazzo; the operation declares none or several non-JSON types)\n")
	}
	for _, r := range body.Replacements {
		val, _ := jsonMarshal(r.Value, "", "")
		fmt.Fprintf(b, "  // replacement: %s = %s\n", commentText("  ", r.Target), val)
		if !payload.PointerTarget(r) {
			fmt.Fprintf(b, "  // warning: replacement target %s not applied: %s targets are not supported\n", commentText("  ", strconv.Quote(r.Target)), commentText("  ", r.TargetSelectorType))
		}
	}
	for _, u := range unresolved {
		fmt.Fprintf(b, "  // warning: replacement target %q did not resolve in the payload\n", u)
	}
	name := ids.declare("$step-body."+stepID, jsIdent(stepID)+"Body")
	if s, ok := effective.(string); ok {
		value, _ := jsBodyValue(s, ids) // a string value never errors
		fmt.Fprintf(b, "  const %s = %s;\n", name, value)
		return name
	}
	if raw, err := jsBodyValue(effective, ids); err == nil {
		fmt.Fprintf(b, "  const %s = %s;\n", name, raw)
		// k6 form-encodes a plain object body itself.
		if _, isMap := effective.(map[string]any); isMap && isFormMediaType(ct) {
			return name
		}
		return "JSON.stringify(" + name + ")"
	}
	fmt.Fprintf(b, "  const %s = %s;\n", name, jsString(fmt.Sprintf("%v", effective)))
	return name
}

func isFormMediaType(ct string) bool {
	mt, _, err := mime.ParseMediaType(ct)
	return err == nil && mt == "application/x-www-form-urlencoded"
}

// jsBodyValue renders a requestBody value as a JS expression: declared
// runtime expressions are swapped for sentinels before a single JSON
// marshal (indented JSON is valid JS), then the quoted sentinels become
// bare identifiers.
func jsBodyValue(v any, ids *identTable) (string, error) {
	// A sentinel base absent from the payload guarantees a literal can
	// never be mistaken for a swapped expression.
	probe, err := jsonMarshal(v, "", "")
	if err != nil {
		return "", err
	}
	base := "__arazzo_expr_"
	for strings.Contains(probe, base) {
		base = "_" + base
	}
	var idents []string
	swapped := swapBodyExprs(v, ids, base, &idents)
	raw, err := jsonMarshal(swapped, "  ", "  ")
	if err != nil {
		return "", err
	}
	for i, ident := range idents {
		raw = strings.Replace(raw, `"`+bodyExprSentinel(base, i)+`"`, ident, 1)
	}
	return raw, nil
}

func swapBodyExprs(v any, ids *identTable, base string, repls *[]string) any {
	switch t := v.(type) {
	case string:
		if jsExpr, isExpr := exprIdent(t, ids); isExpr {
			*repls = append(*repls, jsExpr)
			return bodyExprSentinel(base, len(*repls)-1)
		}
		if lit, ok := jsTemplateLiteral(t, ids); ok {
			*repls = append(*repls, lit)
			return bodyExprSentinel(base, len(*repls)-1)
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = swapBodyExprs(val, ids, base, repls)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = swapBodyExprs(val, ids, base, repls)
		}
		return out
	default:
		return v
	}
}

// jsTemplateLiteral renders a string carrying embedded {$expr}
// occurrences as a JS template literal (`Total: ${total}`). Only
// expressions resolving to a declared identifier are interpolated;
// ok is false when none does.
func jsTemplateLiteral(s string, ids *identTable) (string, bool) {
	locs := expr.EmbeddedRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return "", false
	}
	var b strings.Builder
	b.WriteString("`")
	last := 0
	interpolated := false
	for _, loc := range locs {
		jsExpr, isExpr := exprIdent(s[loc[2]:loc[3]], ids)
		if !isExpr {
			continue
		}
		b.WriteString(jsTemplateEscaper.Replace(s[last:loc[0]]))
		b.WriteString("${" + jsExpr + "}")
		last = loc[1]
		interpolated = true
	}
	if !interpolated {
		return "", false
	}
	b.WriteString(jsTemplateEscaper.Replace(s[last:]))
	b.WriteString("`")
	return b.String(), true
}

// jsTemplateEscaper protects the characters that JS template literals
// treat as syntax.
// A raw CR would be read as LF (template literals normalise line ends).
var jsTemplateEscaper = strings.NewReplacer("\\", "\\\\", "`", "\\`", "${", "\\${", "\r", "\\r")

// bodyExprSentinel is plain ASCII so its JSON encoding is the quoted
// sentinel itself.
func bodyExprSentinel(base string, i int) string {
	return fmt.Sprintf("%s%d__", base, i)
}

// checkEntries splits the step's success criteria into check() entries
// (simple conditions against a literal) and the rest, which stay
// comments rather than guesses, so the script never asserts something it
// did not actually translate.
func checkEntries(stepID string, crits []model.SuccessCriterion, labels map[string]int) (entries, unchecked []string) {
	for _, c := range crits {
		if pred, ok := criterionPredicate(c); ok {
			entries = append(entries, fmt.Sprintf("    %s: (r) => %s,\n", jsString(checkLabel(stepID, c, labels)), pred))
		} else {
			unchecked = append(unchecked, c.Describe())
		}
	}
	return entries, unchecked
}

// checkLabel names a check() entry. The context is part of the label.
func checkLabel(stepID string, c model.SuccessCriterion, seen map[string]int) string {
	label := stepID + ": " + c.Condition
	if c.Context != "" {
		label += " (" + c.Context + ")"
	}
	return uniqueLabel(label, seen)
}

// uniqueLabel suffixes a counter to a label already in seen. A JS object
// keeps only the last of duplicate keys and k6 merges checks of the same
// name, so two checks never share a label.
func uniqueLabel(label string, seen map[string]int) string {
	seen[label]++
	if n := seen[label]; n > 1 {
		return uniqueLabel(fmt.Sprintf("%s #%d", label, n), seen)
	}
	return label
}

func writeUnchecked(b *strings.Builder, unchecked []string) {
	for _, u := range unchecked {
		fmt.Fprintf(b, "  // not checked: %s\n", commentText("  ", u))
	}
}

// writeCaptures declares one constant per output, namespaced by step id
// (<stepId>_<outputName>) so a later step's $steps.<stepId>.outputs.<o>
// reference resolves to the same identifier. A translated output that
// reads undefined (missing field or header) fails its check and ends the
// iteration, as a failed Hurl capture does, so no later request is built
// from it.
func writeCaptures(b *strings.Builder, resVar, stepID string, outs []model.OutputEntry, ids *identTable, labels map[string]int) {
	var present []string
	for _, o := range outs {
		name := ids.declare(stepOutputKey(stepID, o.Name), jsIdent(stepID)+"_"+jsIdent(o.Name))
		source, supported := o.RuntimeExpression()
		capture := ""
		if supported {
			capture, supported = translateCaptureExpr(resVar, source)
		} else {
			source = o.Source()
		}
		if !supported {
			capture = "null; // unsupported: " + commentText("  ", source)
		}
		fmt.Fprintf(b, "  const %s = %s;\n", name, capture)
		if supported {
			label := uniqueLabel(stepID+": output "+o.Name, labels)
			present = append(present, fmt.Sprintf("    %s: %s !== undefined,\n", jsString(label), name))
		}
	}
	if len(present) > 0 {
		fmt.Fprintf(b, "  if (!check(%s, {\n%s  })) return;\n", resVar, strings.Join(present, ""))
	}
}

// resolveRequestLine returns the HTTP method and path template (a JS
// backtick-literal body, without the base URL) for the step, or
// ok=false when its operation reference could not be resolved.
func resolveRequestLine(s model.Step, sources map[string]*oasresolver.Source, ids *identTable) (op oasresolver.Operation, method, path string, ok bool) {
	op, ok = oasresolver.ResolveStepOperation(s, sources)
	if !ok {
		return oasresolver.Operation{}, "", "", false
	}
	// The caller prefixes a base-URL constant, never op.BaseURL: requests
	// stay environment-agnostic.
	return op, op.Method, substitutePathParams(op.Path, s.Parameters, ids), true
}

var pathPlaceholderRe = regexp.MustCompile(`\{([^{}/]+)\}`)

// substitutePathParams fills every {name} placeholder in one pass, so a
// value containing another placeholder is never substituted again. The
// path's own text lands in the backtick URL literal, hence the escaping,
// and must stay one path, hence EscapePath.
func substitutePathParams(path string, params []model.Parameter, ids *identTable) string {
	values := map[string]string{}
	for _, p := range params {
		if _, seen := values[p.Name]; p.In == "path" && !seen {
			values[p.Name] = encodedURLValue(p.Value, ids)
		}
	}
	var b strings.Builder
	text := 0
	for _, loc := range pathPlaceholderRe.FindAllStringSubmatchIndex(path, -1) {
		value, ok := values[path[loc[2]:loc[3]]]
		if !ok {
			continue
		}
		b.WriteString(jsTemplateEscaper.Replace(oasresolver.EscapePath(path[text:loc[0]])))
		b.WriteString(value)
		text = loc[1]
	}
	b.WriteString(jsTemplateEscaper.Replace(oasresolver.EscapePath(path[text:])))
	return b.String()
}

// queryString builds the URL query suffix (?a=1&b=2) from the step's
// query parameters, or "" when there are none.
func queryString(params []model.Parameter, ids *identTable) string {
	var parts []string
	for _, p := range params {
		if p.In != "query" {
			continue
		}
		parts = append(parts, uriComponent(p.Name)+"="+encodedURLValue(p.Value, ids))
	}
	if len(parts) == 0 {
		return ""
	}
	return "?" + strings.Join(parts, "&")
}

// headersObject renders the step's header parameters as a JS object
// literal for the request params. When the effective content type is
// known and the step declares no explicit Content-Type header, it is
// added so k6 does not fall back to text/plain for a string body. A
// header HTTP cannot carry is left out with a comment. An empty set
// yields "{}".
func headersObject(b *strings.Builder, params []model.Parameter, contentType string, ctKnown bool, ids *identTable) string {
	var entries []string
	hasCT := false
	for _, p := range params {
		if p.In != "header" {
			continue
		}
		if headerNotSent(b, p.Name, paramText(p.Value)) {
			continue
		}
		hasCT = hasCT || strings.EqualFold(p.Name, "content-type")
		entries = append(entries, fmt.Sprintf("%s: %s", jsString(p.Name), headerValue(p.Value, ids)))
	}
	if ctKnown && !hasCT && !headerNotSent(b, "Content-Type", contentType) {
		entries = append([]string{fmt.Sprintf("%s: %s", jsString("Content-Type"), jsString(contentType))}, entries...)
	}
	if len(entries) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}

// headerNotSent writes a comment and reports true when the header is not
// valid HTTP.
func headerNotSent(b *strings.Builder, name, value string) bool {
	problem := oasresolver.HeaderProblem(name, value)
	if problem != "" {
		fmt.Fprintf(b, "  // not sent: header %s = %s: %s\n", commentText("  ", strconv.Quote(name)), commentText("  ", strconv.Quote(value)), problem)
	}
	return problem != ""
}

// cookiesObject renders the step's cookie parameters as a JS object
// literal for the request params, or "" when there are none.
func cookiesObject(params []model.Parameter, ids *identTable) string {
	var entries []string
	for _, p := range params {
		if p.In != "cookie" {
			continue
		}
		entries = append(entries, fmt.Sprintf("%s: %s", jsString(p.Name), headerValue(p.Value, ids)))
	}
	if len(entries) == 0 {
		return ""
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}

// querystringValue returns the rendered whole-query-string parameter
// for interpolation inside the URL literal, or "".
func querystringValue(params []model.Parameter, ids *identTable) string {
	for _, p := range params {
		if p.In == "querystring" {
			return templateValue(p.Value, ids)
		}
	}
	return ""
}

// encodedURLValue renders a path or query parameter value for the
// backtick URL literal, percent-encoded like encodeURIComponent: literal
// text at generation time, declared runtime expressions (whole-string or
// embedded {$expr}) at run time.
func encodedURLValue(v any, ids *identTable) string {
	s := paramText(v)
	if jsExpr, isExpr := exprIdent(s, ids); isExpr {
		return "${encodeURIComponent(" + jsExpr + ")}"
	}
	var b strings.Builder
	text := 0
	for _, loc := range expr.EmbeddedRe.FindAllStringSubmatchIndex(s, -1) {
		jsExpr, isExpr := exprIdent(s[loc[2]:loc[3]], ids)
		if !isExpr {
			continue
		}
		b.WriteString(uriComponent(s[text:loc[0]]))
		b.WriteString("${encodeURIComponent(" + jsExpr + ")}")
		text = loc[1]
	}
	b.WriteString(uriComponent(s[text:]))
	return b.String()
}

// uriComponent percent-encodes s as JS encodeURIComponent would (minus
// its few unescaped sub-delims), which also leaves nothing a template
// literal treats as syntax.
func uriComponent(s string) string {
	return strings.ReplaceAll(neturl.QueryEscape(s), "+", "%20")
}

// paramText is the wire text of a parameter value: strings as is, other
// values as JSON (3, true, null, {"a":1}), never Go's %v syntax.
func paramText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if raw, err := jsonMarshal(v, "", ""); err == nil {
		return raw
	}
	return fmt.Sprint(v)
}

// templateValue renders the whole-query-string parameter for the backtick
// URL literal, unencoded since it is already a query string: declared
// runtime expressions become ${identifier}, literal text is escaped and
// its control characters percent-encoded, as hurlgen sends them.
func templateValue(v any, ids *identTable) string {
	if s, ok := v.(string); ok {
		if jsExpr, isExpr := exprIdent(s, ids); isExpr {
			return "${" + jsExpr + "}"
		}
		// The value lands inside the request's backtick URL literal, so
		// literal text must be escaped; the {$expr} pattern survives the
		// escaper untouched.
		return expr.EmbeddedRe.ReplaceAllStringFunc(jsTemplateEscaper.Replace(percentEncodeControls(s)), func(m string) string {
			if jsExpr, isExpr := exprIdent(m[1:len(m)-1], ids); isExpr {
				return "${" + jsExpr + "}"
			}
			return m
		})
	}
	return jsTemplateEscaper.Replace(percentEncodeControls(paramText(v)))
}

func percentEncodeControls(s string) string {
	var b strings.Builder
	for _, r := range s {
		if !unicode.IsControl(r) {
			b.WriteRune(r)
			continue
		}
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// headerValue renders a header parameter as a JS expression: declared
// runtime expressions become the bare identifier (whole-string) or a
// template literal (embedded {$expr}), plain strings are quoted.
func headerValue(v any, ids *identTable) string {
	if s, ok := v.(string); ok {
		if jsExpr, isExpr := exprIdent(s, ids); isExpr {
			return jsExpr
		}
		if lit, ok := jsTemplateLiteral(s, ids); ok {
			return lit
		}
		return jsString(s)
	}
	return jsString(paramText(v))
}

// translateCaptureExpr maps an Arazzo output expression to the JS that
// reads it from the response. Recognised forms:
//
//	$response.body        ->  res.json()         (whole parsed body)
//	$response.body#/path  ->  res.json('path')   (gjson selector)
//	$statusCode           ->  res.status
//	$response.header.Name ->  headerOf(res, "Name")  (case-insensitive)
//
// Anything else returns ok=false.
func translateCaptureExpr(resVar, s string) (string, bool) {
	switch e := expr.Parse(s); e.Kind {
	case expr.KindResponseBody:
		if e.HasPointer {
			return fmt.Sprintf("%s.json(%s)", resVar, jsString(jsonPointerToGJSON(e.Pointer))), true
		}
		return resVar + ".json()", true
	case expr.KindStatusCode:
		return resVar + ".status", true
	case expr.KindResponseHeader:
		return fmt.Sprintf("headerOf(%s, %s)", resVar, jsString(e.Name)), true
	}
	return "", false
}

// captureReads returns the JS of every translated output capture, one per
// line, so the helper emission also sees the helpers captures call.
func captureReads(steps []model.Step) string {
	var reads []string
	for _, s := range steps {
		if s.WorkflowID != "" || s.IsAsync() {
			continue
		}
		for _, o := range s.Outputs {
			if e, ok := o.RuntimeExpression(); ok {
				if read, supported := translateCaptureExpr("r", e); supported {
					reads = append(reads, read)
				}
			}
		}
	}
	return strings.Join(reads, "\n")
}

// criterionPredicate translates a criterion into one JS boolean over the
// response r, or ok=false when any part of it has no faithful form, so a
// criterion is never half-checked. JSONPath and XPath criteria stay
// comments: k6 has no evaluator for either.
func criterionPredicate(c model.SuccessCriterion) (string, bool) {
	switch {
	case c.IsSimple():
		conds, ok := expr.ParseConjunction(c.Condition)
		if !ok {
			return "", false
		}
		preds := make([]string, len(conds))
		for i, cond := range conds {
			if !translatable(cond) {
				return "", false
			}
			preds[i] = predicate(cond)
		}
		return strings.Join(preds, " && "), true
	case c.Type == "regex":
		return regexPredicate(c)
	}
	return "", false
}

// translatable reports whether a simple condition maps to a check
// predicate: ordering operators only on numbers.
func translatable(cond expr.Condition) bool {
	return cond.Op == "==" || cond.Op == "!=" || cond.Kind == expr.LiteralNumber
}

// regexPredicate tests a regex criterion against the context value. The
// pattern must read the same in Go's RE2 and in JavaScript: inline flags,
// named groups, \A, \z and \p have no JS equivalent without flags, so
// such patterns stay comments instead of being misread. Embedded {$...}
// expressions are left untranslated.
func regexPredicate(c model.SuccessCriterion) (string, bool) {
	if strings.Contains(c.Condition, "{$") || !jsCompatibleRegex(c.Condition) {
		return "", false
	}
	subj, ok := expr.ParseSubject(c.Context)
	if !ok {
		return "", false
	}
	var value string
	switch {
	case subj.Subject == expr.SubjectStatus:
		value = "r.status"
	case subj.Subject == expr.SubjectHeader:
		value = fmt.Sprintf("headerOf(r, %s)", jsString(subj.HeaderName))
	case !subj.HasPointer:
		value = "r.body"
	default:
		value = fmt.Sprintf("bodyAt(r, %s)", jsString(jsonPointerToGJSON(subj.Pointer)))
	}
	return fmt.Sprintf("matchesRe(%s, %s)", value, jsString(c.Condition)), true
}

// jsIncompatibleRegexRe also catches RE2's POSIX classes ([[:digit:]]),
// which JS reads as a plain character set.
var jsIncompatibleRegexRe = regexp.MustCompile(`\(\?[^:]|\\[AzpP]|\[:\^?[a-z]+:\]`)

func jsCompatibleRegex(p string) bool {
	if _, err := regexp.Compile(p); err != nil {
		return false
	}
	return !jsIncompatibleRegexRe.MatchString(p)
}

// predicate renders a translatable condition as a JS boolean over the
// response r. Strings compare case-insensitively and numeric strings are
// coerced, as the Arazzo spec requires; headers are always text, so a
// number or boolean literal is compared against the header's text. A !=
// fails when the value is missing (absent field, non-JSON body) rather
// than passing vacuously. The helpers come from criteriaHelpers.
func predicate(c expr.Condition) string {
	if c.Subject == expr.SubjectStatus {
		return fmt.Sprintf("r.status %s %s", jsOp(c.Op), c.Value)
	}
	header := c.Subject == expr.SubjectHeader
	var value string
	switch {
	case header:
		value = fmt.Sprintf("headerOf(r, %s)", jsString(c.HeaderName))
	case !c.HasPointer && c.Kind == expr.LiteralString:
		value = "r.body"
	case !c.HasPointer:
		value = "bodyAt(r)"
	default:
		value = fmt.Sprintf("bodyAt(r, %s)", jsString(jsonPointerToGJSON(c.Pointer)))
	}
	var cmp string
	switch {
	case c.Kind == expr.LiteralString, header && c.Kind == expr.LiteralBool:
		cmp = fmt.Sprintf("sameText(%s, %s)", value, jsString(c.Value))
		if c.Op == "!=" {
			cmp = "!" + cmp
		}
	case c.Kind == expr.LiteralNumber && (header || c.Op != "==" && c.Op != "!="):
		cmp = fmt.Sprintf("asNumber(%s) %s %s", value, jsOp(c.Op), c.Value)
	default:
		cmp = fmt.Sprintf("%s %s %s", value, jsOp(c.Op), c.Value)
	}
	if c.Op == "!=" {
		return value + " !== undefined && " + cmp
	}
	return cmp
}

func jsOp(op string) string {
	switch op {
	case "==":
		return "==="
	case "!=":
		return "!=="
	}
	return op
}

type jsHelper struct{ name, src string }

// criteriaHelpers are emitted only when a check or an output capture
// calls them: reads never throw on a non-JSON body or a missing header,
// so a failed read fails the check instead of aborting the iteration. bodyAt without a path
// reads the whole body: gjson reads "" as the empty-string key.
var criteriaHelpers = []jsHelper{
	{"bodyAt", `function bodyAt(r, path) { try { return path === undefined ? r.json() : r.json(path); } catch (e) { return undefined; } }`},
	{"headerOf", `function headerOf(r, name) { const k = Object.keys(r.headers).find((h) => h.toLowerCase() === name.toLowerCase()); return k === undefined ? undefined : r.headers[k]; }`},
	{"sameText", `function sameText(v, s) { return typeof v === "string" && v.toLowerCase() === s.toLowerCase(); }`},
	{"asNumber", `function asNumber(v) { return typeof v === "number" ? v : typeof v === "string" && v.trim() !== "" ? Number(v) : NaN; }`},
}

// regexHelper fails a null, missing or structured context, as the spec
// requires of a regex criterion.
const regexHelper = `function matchesRe(v, src) { return (typeof v === "string" || typeof v === "number" || typeof v === "boolean") && new RegExp(src).test(String(v)); }

`

func writeHelpers(b *strings.Builder, preds string) {
	var used []string
	for _, h := range criteriaHelpers {
		if strings.Contains(preds, h.name+"(") {
			used = append(used, h.src)
		}
	}
	if len(used) > 0 {
		b.WriteString("// Response helpers: Arazzo compares strings case-insensitively\n// and coerces numeric strings for numeric comparisons.\n")
		b.WriteString(strings.Join(used, "\n") + "\n\n")
	}
	if strings.Contains(preds, "matchesRe(") {
		b.WriteString(regexHelper)
	}
}

// checkPredicates returns every emitted check predicate, one per line, so
// the helper emission can see which helpers are called.
func checkPredicates(steps []model.Step) string {
	var preds []string
	for _, s := range steps {
		if s.WorkflowID != "" || s.IsAsync() {
			continue
		}
		var stepPreds []string
		for _, c := range s.SuccessCriteria {
			if pred, ok := criterionPredicate(c); ok {
				stepPreds = append(stepPreds, pred)
			}
		}
		preds = append(preds, stepPreds...)
		// Mirrors writeRetryLoop: the retry criteria reach the script only
		// in a polling loop, and only when every one of them translates.
		if a, limit, ok := s.SelfRetry(); ok && limit > 0 && len(stepPreds) > 0 {
			var retryPreds []string
			for _, c := range a.Criteria {
				if pred, ok := criterionPredicate(c); ok {
					retryPreds = append(retryPreds, pred)
				}
			}
			if len(retryPreds) == len(a.Criteria) {
				preds = append(preds, retryPreds...)
			}
		}
	}
	return strings.Join(preds, "\n")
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
			if _, ok := criterionPredicate(c); ok {
				checked++
			}
		}
	}
	return checked, total
}

// exprIdent reports whether s is an inline Arazzo runtime expression
// whose name is declared and, if so, the JS expression it maps to.
func exprIdent(s string, ids *identTable) (string, bool) {
	out := translateInlineExpr(s, ids)
	return out, out != s
}

// translateInlineExpr maps an inline runtime expression to the JS
// expression reading its value ($inputs.foo -> foo, $steps.s.outputs.o
// -> s_o); an unrecognised form, or a name with no declared identifier
// (undeclared input, output of a step that produces no captures), is
// returned unchanged so it stays visible in the script. A
// #/<json-pointer> suffix becomes a bracket chain on the parsed value
// (arrays accept string indices in JS, so every segment is emitted as a
// string key).
func translateInlineExpr(s string, ids *identTable) string {
	e := expr.Parse(s)
	var key string
	switch e.Kind {
	case expr.KindInput:
		key = inputKey(e.Name)
	case expr.KindStepOutput:
		key = stepOutputKey(e.Name, e.OutputName)
	default:
		return s
	}
	base, declared := ids.lookup(key)
	if !declared {
		return s
	}
	if !e.HasPointer {
		return base
	}
	var b strings.Builder
	if e.Kind == expr.KindInput {
		// Inputs come from __ENV as strings: parse per reference so a
		// whole-value use of the same input stays a plain string.
		b.WriteString("asJson(" + base + ")")
	} else {
		b.WriteString(base)
	}
	for _, seg := range strings.Split(e.Pointer, "/") {
		b.WriteString("[" + jsString(expr.UnescapeJSONPointer(seg)) + "]")
	}
	return b.String()
}

// jsonPointerToGJSON converts the body of a JSON Pointer (after '#/')
// to the gjson selector k6's Response.json() expects.
func jsonPointerToGJSON(ptr string) string {
	segs := strings.Split(ptr, "/")
	for i, seg := range segs {
		segs[i] = gjsonEscape(expr.UnescapeJSONPointer(seg))
	}
	return strings.Join(segs, ".")
}

// gjsonEscape backslash-escapes every ASCII punctuation character but _
// and -, as gjson.Escape does: gjson reads a backslashed character
// literally, and this covers all its path syntax (. * ? | # @ { } [ ] : ,).
func gjsonEscape(seg string) string {
	var b strings.Builder
	for _, r := range seg {
		if strings.ContainsRune(gjsonSyntax, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

const gjsonSyntax = "!\"#$%&'()*+,./:;<=>?@[\\]^`{|}~"

// commentText keeps multi-line text inside a // comment: every line
// terminator JS recognises starts a new comment line at indent.
func commentText(indent, s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(s)
	return strings.ReplaceAll(s, "\n", "\n"+indent+"// ")
}

// jsIdent turns an arbitrary name into a valid JS identifier: every
// character outside [A-Za-z0-9_] becomes '_', and a leading digit is
// prefixed with '_'. Applied consistently to declarations and references.
func jsIdent(name string) string {
	var b strings.Builder
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			if i == 0 {
				b.WriteRune('_')
			}
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// jsString encodes v as a JS string literal (JSON string encoding is
// valid JS).
func jsString(v string) string {
	raw, err := jsonMarshal(v, "", "")
	if err != nil {
		return `""`
	}
	return raw
}

// jsDefault renders an input default as a JS literal, falling back to an
// empty string when the workflow declares no default.
func jsDefault(v any) string {
	if v == nil {
		return `''`
	}
	if raw, err := jsonMarshal(v, "", ""); err == nil {
		return raw
	}
	return `''`
}

// jsonMarshal encodes v as JSON with HTML escaping disabled, so JS
// operators like '<' in k6 threshold expressions survive verbatim; a
// non-empty indent pretty-prints (indented JSON is valid JS).
func jsonMarshal(v any, prefix, indent string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent != "" {
		enc.SetIndent(prefix, indent)
	}
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}
