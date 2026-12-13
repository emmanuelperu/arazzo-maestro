// Package mdgen renders an Arazzo workflow as agent-facing Markdown.
//
// Every document value is untrusted: identifiers, expressions and
// payload text go into code spans or fenced blocks sized above their
// longest backtick run, and prose (summary, description) is emitted as
// escaped plain text on a single line, so no value can open a heading,
// list item, table, link, HTML block or fence.
package mdgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// Generate returns the Markdown description of a single workflow.
// sources, keyed by sourceDescription name, resolve each step's
// operation to its HTTP method and path; a step whose source is absent
// shows its raw reference.
func Generate(wf model.Workflow, sources map[string]*oasresolver.Source) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Workflow %s\n\n", code(wf.WorkflowID))
	if wf.Summary != "" {
		fmt.Fprintf(&b, "**Summary:** %s\n\n", prose(wf.Summary))
	}
	if wf.Description != "" {
		fmt.Fprintf(&b, "**Description:** %s\n\n", prose(wf.Description))
	}
	if len(wf.DependsOn) > 0 {
		fmt.Fprintf(&b, "**Depends on workflows:** %s\n\n", codeList(wf.DependsOn))
	}

	b.WriteString("## Inputs\n\n")
	switch {
	case !wf.InputsDeclared && len(wf.Inputs) == 0:
		b.WriteString("None declared.\n\n")
	case len(wf.Inputs) == 0:
		b.WriteString("Declared by a JSON Schema this tool does not expand into individual properties: read it in the Arazzo document.\n\n")
	}
	if wf.InputsRef != "" {
		fmt.Fprintf(&b, "Schema reference (not resolved): %s\n\n", code(wf.InputsRef))
	}
	for _, in := range wf.Inputs {
		b.WriteString(input(in))
	}
	if len(wf.Inputs) > 0 {
		b.WriteString("\n")
	}

	b.WriteString("## Steps\n\n")
	b.WriteString("Steps run in the order below unless an action transfers control.\n\n")
	for i, s := range wf.Steps {
		writeStep(&b, i+1, s, sources)
	}

	b.WriteString("## Outputs\n\n")
	if len(wf.Outputs) == 0 {
		b.WriteString("None declared.\n")
	}
	for _, o := range wf.Outputs {
		fmt.Fprintf(&b, "- %s\n", output(o))
	}
	return b.String()
}

func input(in model.InputProperty) string {
	var attrs []string
	if in.Type != "" {
		attrs = append(attrs, "type "+code(in.Type))
	}
	if in.Required {
		attrs = append(attrs, "required")
	} else {
		attrs = append(attrs, "optional")
	}
	if in.Default != nil {
		attrs = append(attrs, "default "+value(in.Default))
	}
	return fmt.Sprintf("- %s (%s)\n", code(in.Name), strings.Join(attrs, ", "))
}

func writeStep(b *strings.Builder, n int, s model.Step, sources map[string]*oasresolver.Source) {
	fmt.Fprintf(b, "### Step %d: %s\n\n", n, code(s.StepID))
	if s.Description != "" {
		fmt.Fprintf(b, "**Description:** %s\n\n", prose(s.Description))
	}

	fmt.Fprintf(b, "- **Target:** %s\n", target(s, sources))
	if s.CorrelationID != "" {
		fmt.Fprintf(b, "- **Correlation id:** %s\n", code(s.CorrelationID))
	}
	if s.Timeout > 0 {
		fmt.Fprintf(b, "- **Timeout:** %d ms\n", s.Timeout)
	}
	if len(s.DependsOn) > 0 {
		fmt.Fprintf(b, "- **Depends on steps:** %s\n", codeList(s.DependsOn))
	}
	if len(s.Parameters) > 0 {
		label := "Parameters"
		if s.WorkflowID != "" {
			label = "Parameters (inputs of the called workflow)"
		}
		fmt.Fprintf(b, "- **%s:**\n", label)
		for _, p := range s.Parameters {
			fmt.Fprintf(b, "  - %s\n", parameter(p))
		}
	}
	if s.RequestBody != nil {
		writeRequestBody(b, *s.RequestBody)
	}

	if len(s.SuccessCriteria) == 0 {
		b.WriteString("- **Success criteria:** none declared\n")
	} else {
		b.WriteString("- **Success criteria** (all must be satisfied):\n")
		for _, c := range s.SuccessCriteria {
			fmt.Fprintf(b, "  - %s\n", criterion(c))
		}
	}

	if len(s.OnSuccess) == 0 {
		b.WriteString("- **On success:** not declared; the next sequential step shall be executed (spec default)\n")
	} else {
		b.WriteString("- **On success** (the first matching action is executed):\n")
		for _, a := range s.OnSuccess {
			writeAction(b, successAction(a), a.Criteria, a.Parameters)
		}
	}
	if len(s.OnFailure) == 0 {
		b.WriteString("- **On failure:** not declared; the default behavior is to break and return (spec default)\n")
	} else {
		b.WriteString("- **On failure** (the first matching action is executed):\n")
		for _, a := range s.OnFailure {
			writeAction(b, failureAction(a, s.StepID), a.Criteria, a.Parameters)
		}
	}

	if len(s.Outputs) > 0 {
		b.WriteString("- **Outputs:**\n")
		for _, o := range s.Outputs {
			fmt.Fprintf(b, "  - %s\n", output(o))
		}
	}
	b.WriteString("\n")
}

func target(s model.Step, sources map[string]*oasresolver.Source) string {
	var ref string
	switch {
	case s.WorkflowID != "":
		return "calls workflow " + code(s.WorkflowID)
	case s.OperationID != "":
		ref = "operationId " + code(s.OperationID)
	case s.OperationPath != "":
		ref = "operationPath " + code(s.OperationPath)
	case s.ChannelPath != "":
		ref = "channelPath " + code(s.ChannelPath)
	}
	if s.IsAsync() {
		if ref == "" {
			ref = "no operation or channel declared"
		}
		return s.AsyncKind() + ", " + ref + " (AsyncAPI documents are not resolved)"
	}
	if ref == "" {
		return "no operation declared"
	}
	op, ok := oasresolver.ResolveStepOperation(s, sources)
	if !ok {
		return ref + " (not resolved against a loaded OpenAPI source: HTTP method and path unknown)"
	}
	out := code(op.Method + " " + op.Path)
	if name, ok := oasresolver.StepSource(s, sources); ok {
		out += " on source " + code(name)
	}
	return out + " (" + ref + ")"
}

func parameter(p model.Parameter) string {
	if p.Reference != "" {
		return "unresolved reference " + code(p.Reference)
	}
	out := code(p.Name)
	if p.In != "" {
		out += " in " + code(p.In)
	}
	out += ": " + value(p.Value)
	if p.Inherited {
		out += " (from the workflow parameters)"
	}
	return out
}

func writeRequestBody(b *strings.Builder, body model.RequestBody) {
	if body.ContentType == "" {
		b.WriteString("- **Request body** (content type not declared: refer to the Content-Type of the targeted operation)")
	} else {
		fmt.Fprintf(b, "- **Request body** (content type %s)", code(body.ContentType))
	}
	if body.Payload == nil {
		b.WriteString(": no payload declared\n")
	} else {
		b.WriteString(":\n")
		b.WriteString(fence(payload(body.Payload), "  "))
	}
	if len(body.Replacements) > 0 {
		b.WriteString("- **Payload replacements:**\n")
		for _, r := range body.Replacements {
			line := code(r.Target)
			if r.TargetSelectorType != "" {
				line += " (" + code(r.TargetSelectorType) + ")"
			}
			fmt.Fprintf(b, "  - %s set to %s\n", line, value(r.Value))
		}
	}
}

func criterion(c model.SuccessCriterion) string {
	var attrs []string
	if c.Type != "" {
		typ := "type " + code(c.Type)
		if c.TypeVersion != "" {
			typ += " version " + code(c.TypeVersion)
		}
		attrs = append(attrs, typ)
	}
	if c.Context != "" {
		attrs = append(attrs, "context "+code(c.Context))
	}
	out := code(c.Condition)
	if len(attrs) > 0 {
		out += " (" + strings.Join(attrs, ", ") + ")"
	}
	return out
}

func writeAction(b *strings.Builder, line string, criteria []model.SuccessCriterion, params []model.Parameter) {
	fmt.Fprintf(b, "  - %s\n", line)
	for _, c := range criteria {
		fmt.Fprintf(b, "    - criterion: %s\n", criterion(c))
	}
	for _, p := range params {
		fmt.Fprintf(b, "    - parameter: %s\n", parameter(p))
	}
}

func successAction(a model.SuccessAction) string {
	if a.Reference != "" {
		return "unresolved reference " + code(a.Reference)
	}
	var out string
	switch a.Type {
	case "end":
		out = "`end`: the workflow ends and returns to the caller with its outputs"
	case "goto":
		out = "`goto` " + gotoTarget(a.StepID, a.WorkflowID)
	default:
		out = "type " + code(a.Type)
	}
	return out + actionSuffix(a.Name, a.Inherited, "successActions")
}

func failureAction(a model.FailureAction, stepID string) string {
	if a.Reference != "" {
		return "unresolved reference " + code(a.Reference)
	}
	var out string
	switch a.Type {
	case "end":
		out = "`end`: the workflow ends and returns to the caller with its outputs"
	case "goto":
		out = "`goto` " + gotoTarget(a.StepID, a.WorkflowID)
	case "retry":
		out = "`retry` the step"
		if a.RetryAfter > 0 {
			out += " after " + strconv.FormatFloat(a.RetryAfter, 'f', -1, 64) + " s"
		}
		if a.RetryLimitSet {
			out += ", at most " + strconv.Itoa(a.RetryLimit) + " times"
		} else {
			out += ", once (retryLimit not specified: a single retry)"
		}
		if a.WorkflowID != "" || (a.StepID != "" && a.StepID != stepID) {
			out += ", after running " + gotoTarget(a.StepID, a.WorkflowID)
		}
	default:
		out = "type " + code(a.Type)
	}
	return out + actionSuffix(a.Name, a.Inherited, "failureActions")
}

func gotoTarget(stepID, workflowID string) string {
	if workflowID != "" {
		return "workflow " + code(workflowID)
	}
	return "step " + code(stepID)
}

func actionSuffix(name string, inherited bool, field string) string {
	var out string
	if name != "" {
		out += " (named " + code(name) + ")"
	}
	if inherited {
		out += " (from the workflow " + field + ")"
	}
	return out
}

func output(o model.OutputEntry) string {
	if o.Expression != "" || o.Context == "" {
		return code(o.Name) + ": " + code(o.Expression)
	}
	out := code(o.Name) + ": " + code(o.Context)
	if o.Selector != "" {
		out += " selector " + code(o.Selector)
	}
	if o.SelectorType != "" {
		out += " (" + code(o.SelectorType) + ")"
	}
	return out
}

func codeList(items []string) string {
	parts := make([]string, len(items))
	for i, s := range items {
		parts[i] = code(s)
	}
	return strings.Join(parts, ", ")
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

// proseEscaper backslash-escapes the punctuation that starts inline
// Markdown (emphasis, code, links, HTML, entities, tables, strikethrough);
// block markers cannot apply because prose never starts a line.
var proseEscaper = strings.NewReplacer(
	"\r\n", " ", "\r", " ", "\n", " ",
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`,
	"<", `\<`, ">", `\>`, "&", `\&`, "|", `\|`, "~", `\~`,
)

func prose(s string) string {
	return proseEscaper.Replace(strings.TrimSpace(s))
}

// code wraps s in a code span whose delimiter is longer than any
// backtick run inside it; line breaks become spaces, as CommonMark
// renders them in a code span, so the value cannot end the line.
func code(s string) string {
	s = lineBreaks.Replace(s)
	if s == "" {
		return "(empty)"
	}
	delim := strings.Repeat("`", longestRun(s, '`')+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") ||
		(strings.HasPrefix(s, " ") && strings.HasSuffix(s, " ") && strings.TrimLeft(s, " ") != "") {
		s = " " + s + " "
	}
	return delim + s + delim
}

func value(v any) string {
	if s, ok := v.(string); ok {
		return code(s)
	}
	return code(jsonText(v, ""))
}

func payload(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonText(v, "  ")
}

func jsonText(v any, indent string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return fmt.Sprint(v)
	}
	return strings.TrimSuffix(buf.String(), "\n")
}

// fence wraps content in a backtick fenced block longer than any
// backtick run it contains, so no content line can close it. Every line
// carries indent, so the block stays inside its list item.
func fence(content, indent string) string {
	content = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(content)
	delim := strings.Repeat("`", max(3, longestRun(content, '`')+1))
	lines := strings.Split(content, "\n")
	var b strings.Builder
	b.WriteString(indent + delim + "\n")
	for _, line := range lines {
		b.WriteString(indent + line + "\n")
	}
	b.WriteString(indent + delim + "\n")
	return b.String()
}

func longestRun(s string, c byte) int {
	best, run := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			run++
			best = max(best, run)
		} else {
			run = 0
		}
	}
	return best
}
