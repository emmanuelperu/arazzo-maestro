// Package linter validates an Arazzo document in three passes:
//
//  1. JSON Schema (schema.go), official OAI Arazzo schema, catches the
//     structural bulk (types, required fields, enums, formats).
//  2. Internal semantic rules (this file), cross-cutting checks that
//     JSON Schema cannot express: unique IDs across collections,
//     `$steps.X.outputs.Y` reference resolution.
//  3. Cross-file resolution (crossfile.go), loads each
//     `sourceDescriptions[].url` from disk and validates that every
//     step `operationId` points at an operation that actually exists.
//
// Pass 3 is skipped if no base path is provided (tests, programmatic
// use without a file root).
package linter

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

// Severity classifies a linter finding.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Issue is a single linter finding.
type Issue struct {
	Severity Severity
	Path     string
	Message  string
}

func (i Issue) String() string {
	return fmt.Sprintf("[%s] %s: %s", i.Severity, EscapeControl(i.Path), i.Message)
}

// EscapeControl writes each control character as its Go escape: a path
// built from a document id must not break or recolour the output line.
func EscapeControl(s string) string {
	if !strings.ContainsFunc(s, unicode.IsControl) {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			quoted := strconv.QuoteRune(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// recommendedIDPattern is the pattern Arazzo 5.8.4.1 and 5.8.5.1 say a
// workflowId and a stepId SHOULD conform to.
var recommendedIDPattern = regexp.MustCompile(`^[A-Za-z0-9_\-]+$`)

// checkID rejects a control character in an id, since it would break a
// line of a generated file, and warns on any other departure from the
// recommended pattern.
func checkID(id, field, path string) []Issue {
	switch {
	case id == "" || recommendedIDPattern.MatchString(id):
		return nil
	case strings.ContainsFunc(id, unicode.IsControl):
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("%s %q contains a control character", field, id),
		}}
	default:
		return []Issue{{
			Severity: SeverityWarning,
			Path:     path,
			Message:  fmt.Sprintf("%s %q does not match the recommended pattern [A-Za-z0-9_-]+", field, id),
		}}
	}
}

// LintFile is the high-level entry point used by the CLI. It reads the
// file, parses it, and runs the full three-pass linter.
func LintFile(ctx context.Context, path string, remote oasresolver.RemoteOptions) ([]Issue, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, parseErr := parser.ParseBytes(raw)
	// We deliberately don't bail on parse errors: the JSON Schema pass
	// can give a more precise diagnosis on a malformed document. The
	// expansion limits are the exception: schema messages could quote text
	// that aliases repeat without bound.
	var issues []Issue
	if !errors.Is(parseErr, parser.ErrExpansionLimit) {
		issues = Lint(ctx, raw, doc, filepath.Dir(path), remote)
	}
	if parseErr != nil && len(issues) == 0 {
		issues = append(issues, Issue{
			Severity: SeverityError,
			Path:     "<document>",
			Message:  parseErr.Error(),
		})
	}
	return issues, nil
}

// Lint runs all passes. An empty raw skips the schema pass; an empty
// basePath skips cross-file validation.
func Lint(ctx context.Context, raw []byte, doc *model.ArazzoDocument, basePath string, remote oasresolver.RemoteOptions) []Issue {
	var issues []Issue
	issues = append(issues, lintSchema(raw)...)
	issues = append(issues, lintSemantic(doc)...)
	issues = append(issues, lintCrossFile(ctx, doc, basePath, remote)...)
	return issues
}

func lintSemantic(doc *model.ArazzoDocument) []Issue {
	var issues []Issue
	if doc == nil {
		return issues
	}
	if strings.TrimSpace(doc.Arazzo) == "" {
		issues = append(issues, Issue{
			Severity: SeverityError,
			Path:     "arazzo",
			Message:  "missing required top-level field 'arazzo'",
		})
	}
	if len(doc.Workflows) == 0 {
		issues = append(issues, Issue{
			Severity: SeverityWarning,
			Path:     "workflows",
			Message:  "no workflows defined",
		})
	}
	issues = append(issues, checkUniqueWorkflowIDs(doc)...)
	issues = append(issues, checkUniqueSourceNames(doc)...)
	workflowIDs := make(map[string]bool, len(doc.Workflows))
	for _, wf := range doc.Workflows {
		workflowIDs[wf.WorkflowID] = true
	}
	sourceTypes := make(map[string]string, len(doc.SourceDescriptions))
	for _, s := range doc.SourceDescriptions {
		sourceTypes[s.Name] = s.Type
	}
	for i := range doc.Workflows {
		issues = append(issues, lintWorkflow(&doc.Workflows[i], doc, workflowIDs, sourceTypes)...)
	}
	issues = append(issues, checkDependsOnCycles(doc)...)
	return issues
}

// checkUniqueSourceNames enforces the spec's "A unique name for the
// source description": the schema's uniqueItems only rejects entries
// equal as a whole.
func checkUniqueSourceNames(doc *model.ArazzoDocument) []Issue {
	var issues []Issue
	seen := make(map[string]bool, len(doc.SourceDescriptions))
	for _, s := range doc.SourceDescriptions {
		if seen[s.Name] {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     "sourceDescriptions[" + s.Name + "]",
				Message:  fmt.Sprintf("duplicate source description name %q", s.Name),
			})
		}
		seen[s.Name] = true
	}
	return issues
}

// checkDependsOnCycles reports workflows and steps that transitively
// depend on themselves: none of them could ever start. Only references
// inside this document are followed.
func checkDependsOnCycles(doc *model.ArazzoDocument) []Issue {
	var issues []Issue
	var wfOrder, stepOrder []string
	wfEdges := map[string][]string{}
	stepEdges := map[string][]string{}
	stepKey := func(wfID, stepID string) string { return "$workflows." + wfID + ".steps." + stepID }
	for _, wf := range doc.Workflows {
		wfOrder = append(wfOrder, wf.WorkflowID)
		for _, dep := range wf.DependsOn {
			if !strings.HasPrefix(dep, "$") {
				wfEdges[wf.WorkflowID] = append(wfEdges[wf.WorkflowID], dep)
			}
		}
		for _, step := range wf.Steps {
			from := stepKey(wf.WorkflowID, step.StepID)
			stepOrder = append(stepOrder, from)
			for _, dep := range step.DependsOn {
				if !strings.HasPrefix(dep, "$") {
					stepEdges[from] = append(stepEdges[from], stepKey(wf.WorkflowID, dep))
				} else if strings.HasPrefix(dep, "$workflows.") {
					stepEdges[from] = append(stepEdges[from], dep)
				}
			}
		}
	}
	for _, c := range dependsOnCycles(wfOrder, wfEdges) {
		issues = append(issues, Issue{
			Severity: SeverityError,
			Path:     "workflows[" + shortID(c[0]) + "].dependsOn",
			Message:  "dependsOn cycle: " + describeCycle(c, wfEdges),
		})
	}
	for _, c := range dependsOnCycles(stepOrder, stepEdges) {
		wfID, stepID, _ := strings.Cut(strings.TrimPrefix(c[0], "$workflows."), ".steps.")
		issues = append(issues, Issue{
			Severity: SeverityError,
			Path:     "workflows[" + shortID(wfID) + "].steps[" + shortID(stepID) + "].dependsOn",
			Message:  "dependsOn cycle: " + describeCycle(c, stepEdges),
		})
	}
	return issues
}

// maxCycleText bounds the id list of one cycle finding and maxCycleID
// each id in it: a long ring, a dense graph or a huge id would otherwise
// print megabytes.
const (
	maxCycleText = 512
	maxCycleID   = 64
)

// shortID escapes an id and cuts it to maxCycleID bytes.
func shortID(id string) string {
	id = EscapeControl(id)
	if len(id) <= maxCycleID {
		return id
	}
	return strings.ToValidUTF8(id[:maxCycleID], "") + "..."
}

// dependsOnCycles returns the strongly connected components of the
// graph that hold a cycle (Tarjan), one per cycle group, each listed in
// declaration order. Self edges are skipped: they are reported where
// they are declared.
func dependsOnCycles(order []string, edges map[string][]string) [][]string {
	rank := make(map[string]int, len(order))
	for i, n := range order {
		rank[n] = i
	}
	index := map[string]int{}
	low := map[string]int{}
	onStack := map[string]bool{}
	var stack []string
	var components [][]string
	var visit func(n string)
	visit = func(n string) {
		index[n] = len(index)
		low[n] = index[n]
		stack = append(stack, n)
		onStack[n] = true
		for _, m := range edges[n] {
			if _, seen := index[m]; !seen {
				visit(m)
				low[n] = min(low[n], low[m])
			} else if onStack[m] {
				low[n] = min(low[n], index[m])
			}
		}
		if low[n] != index[n] {
			return
		}
		i := slices.Index(stack, n)
		component := slices.Clone(stack[i:])
		for _, m := range component {
			onStack[m] = false
		}
		stack = stack[:i]
		if len(component) > 1 {
			slices.SortFunc(component, func(a, b string) int { return rank[a] - rank[b] })
			components = append(components, component)
		}
	}
	for _, n := range order {
		if _, seen := index[n]; !seen {
			visit(n)
		}
	}
	slices.SortFunc(components, func(a, b []string) int { return rank[a[0]] - rank[b[0]] })
	return components
}

// describeCycle writes a simple cycle as its chain back to the first
// node; a larger group, or one past maxCycleText, as a bounded list of
// its members plus their count.
func describeCycle(component []string, edges map[string][]string) string {
	if chain := simpleCycle(component, edges); chain != nil {
		for i, n := range chain {
			chain[i] = shortID(n)
		}
		if text := strings.Join(chain, " -> "); len(text) <= maxCycleText {
			return text
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d members, ", len(component))
	for i, n := range component {
		n = shortID(n)
		if i > 0 && b.Len()+len(n) > maxCycleText {
			fmt.Fprintf(&b, "and %d more", len(component)-i)
			return b.String()
		}
		b.WriteString(n)
		if i < len(component)-1 {
			b.WriteString(", ")
		}
	}
	return b.String()
}

// simpleCycle returns the component as a chain from its first member
// back to itself when each member depends on exactly one other member,
// nil otherwise.
func simpleCycle(component []string, edges map[string][]string) []string {
	members := make(map[string]bool, len(component))
	for _, n := range component {
		members[n] = true
	}
	next := make(map[string]string, len(component))
	for _, n := range component {
		for _, m := range edges[n] {
			if m == n || !members[m] {
				continue
			}
			if prev, ok := next[n]; ok && prev != m {
				return nil
			}
			next[n] = m
		}
	}
	chain := []string{component[0]}
	for n := next[component[0]]; n != component[0]; n = next[n] {
		chain = append(chain, n)
	}
	return append(chain, component[0])
}

// checkComponentRef reports why a Reusable Object reference stayed
// unresolved (resolution happened at parse time and cleared Reference
// on success, so a non-empty ref here is always a problem).
func checkComponentRef[T any](ref, kind string, components map[string]T, path string) []Issue {
	if ref == "" {
		return nil
	}
	name, ok := parser.ComponentRefName(ref, kind)
	if !ok {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("malformed component reference %q: expected $components.%s.<name>", ref, kind),
		}}
	}
	if _, found := components[name]; !found {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("reference %q: component %q does not exist in components.%s", ref, name, kind),
		}}
	}
	return nil
}

func checkUniqueWorkflowIDs(doc *model.ArazzoDocument) []Issue {
	var issues []Issue
	seen := make(map[string]int, len(doc.Workflows))
	for _, wf := range doc.Workflows {
		if wf.WorkflowID == "" {
			continue
		}
		seen[wf.WorkflowID]++
	}
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		if n := seen[id]; n > 1 {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     "workflows",
				Message:  fmt.Sprintf("duplicate workflowId %q (%d occurrences)", id, n),
			})
		}
	}
	return issues
}

func lintWorkflow(wf *model.Workflow, doc *model.ArazzoDocument, workflowIDs map[string]bool, sourceTypes map[string]string) []Issue {
	comps := doc.Components
	var issues []Issue
	path := "workflows[" + wf.WorkflowID + "]"
	issues = append(issues, checkID(wf.WorkflowID, "workflowId", path)...)
	inputs := declaredInputs(wf, comps.Inputs)

	seenSteps := make(map[string]int, len(wf.Steps))
	for _, step := range wf.Steps {
		if step.StepID == "" {
			continue
		}
		seenSteps[step.StepID]++
	}
	for _, id := range slices.Sorted(maps.Keys(seenSteps)) {
		if n := seenSteps[id]; n > 1 {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path + ".steps",
				Message:  fmt.Sprintf("duplicate stepId %q (%d occurrences)", id, n),
			})
		}
	}

	// Workflow-level outputs may reference any declared step's outputs.
	for _, out := range wf.Outputs {
		issues = append(issues, checkStepsRef(out.Expression, wf, inputs, path+".outputs."+out.Name, -1, false)...)
		issues = append(issues, checkStepsRef(out.Context, wf, inputs, path+".outputs."+out.Name+".context", -1, false)...)
	}

	// Each dependsOn entry must name a workflow of this document or use
	// the $sourceDescriptions.<name>.<workflowId> form.
	for _, dep := range wf.DependsOn {
		if dep == wf.WorkflowID {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path + ".dependsOn",
				Message:  fmt.Sprintf("workflow %q cannot depend on itself", dep),
			})
			continue
		}
		issues = append(issues, checkWorkflowRef(dep, workflowIDs, sourceTypes, path+".dependsOn")...)
	}

	// Workflow-level defaults are validated once, here; their inherited
	// per-step copies are skipped below. A workflow-level default applies
	// to every step, so its expressions may reference any declared step
	// (stepIndex -1, like workflow outputs).
	for pi, p := range wf.Parameters {
		if p.Reference != "" {
			issues = append(issues, checkComponentRef(p.Reference, "parameters", comps.Parameters, fmt.Sprintf("%s.parameters[%d]", path, pi))...)
			continue
		}
		issues = append(issues, checkStepsRefInValue(p.Value, wf, inputs, path+".parameters."+p.Name, -1, false)...)
		issues = append(issues, warnDefaultStepsRef(p.Value, path+".parameters."+p.Name)...)
	}
	issues = append(issues, checkDuplicateParameters(wf.Parameters, path+".parameters")...)
	for ai, a := range wf.SuccessActions {
		if a.Reference != "" {
			issues = append(issues, checkComponentRef(a.Reference, "successActions", comps.SuccessActions, fmt.Sprintf("%s.successActions[%d]", path, ai))...)
			continue
		}
		issues = append(issues, checkAction(a.Type, a.StepID, a.WorkflowID, a.Criteria, a.Parameters, wf, inputs, comps.Parameters, workflowIDs, sourceTypes, path+".successActions["+a.Name+"]", -1)...)
		issues = append(issues, warnDefaultActionStepsRefs(a.Criteria, a.Parameters, path+".successActions["+a.Name+"]")...)
	}
	for ai, a := range wf.FailureActions {
		if a.Reference != "" {
			issues = append(issues, checkComponentRef(a.Reference, "failureActions", comps.FailureActions, fmt.Sprintf("%s.failureActions[%d]", path, ai))...)
			continue
		}
		issues = append(issues, checkAction(a.Type, a.StepID, a.WorkflowID, a.Criteria, a.Parameters, wf, inputs, comps.Parameters, workflowIDs, sourceTypes, path+".failureActions["+a.Name+"]", -1)...)
		issues = append(issues, warnDefaultActionStepsRefs(a.Criteria, a.Parameters, path+".failureActions["+a.Name+"]")...)
	}

	// Step-level expressions can only reference outputs of earlier steps.
	for i, step := range wf.Steps {
		stepPath := fmt.Sprintf("%s.steps[%s]", path, step.StepID)
		issues = append(issues, checkID(step.StepID, "stepId", stepPath)...)
		if step.WorkflowID != "" {
			issues = append(issues, checkWorkflowRef(step.WorkflowID, workflowIDs, sourceTypes, stepPath+".workflowId")...)
		}
		for _, dep := range step.DependsOn {
			issues = append(issues, checkStepDependsOn(dep, step.StepID, wf, doc, sourceTypes, stepPath+".dependsOn")...)
		}
		issues = append(issues, checkAsyncFields(step, doc.SourceDescriptions, stepPath)...)
		issues = append(issues, checkStepsRef(step.CorrelationID, wf, inputs, stepPath+".correlationId", i, false)...)
		// Inherited parameters are validated once at the workflow level
		// above; pi indexes the step's own YAML entries.
		for pi, p := range model.OwnParameters(step.Parameters) {
			if p.Reference != "" {
				// Unresolved reusable entry: its (override) value is never
				// used, so only the reference problem is worth reporting.
				issues = append(issues, checkComponentRef(p.Reference, "parameters", comps.Parameters, fmt.Sprintf("%s.parameters[%d]", stepPath, pi))...)
				continue
			}
			issues = append(issues, checkStepsRefInValue(p.Value, wf, inputs, stepPath+".parameters."+p.Name, i, false)...)
		}
		issues = append(issues, checkDuplicateParameters(model.OwnParameters(step.Parameters), stepPath+".parameters")...)
		if step.RequestBody != nil {
			issues = append(issues, checkStepsRefInValue(step.RequestBody.Payload, wf, inputs, stepPath+".requestBody.payload", i, false)...)
			for ri, r := range step.RequestBody.Replacements {
				issues = append(issues, checkStepsRefInValue(r.Value, wf, inputs, fmt.Sprintf("%s.requestBody.replacements[%d].value", stepPath, ri), i, false)...)
			}
		}
		for _, out := range step.Outputs {
			issues = append(issues, checkStepsRef(out.Expression, wf, inputs, stepPath+".outputs."+out.Name, i, false)...)
			issues = append(issues, checkStepsRef(out.Context, wf, inputs, stepPath+".outputs."+out.Name+".context", i, false)...)
		}
		for _, c := range step.SuccessCriteria {
			issues = append(issues, checkStepsRef(c.Condition, wf, inputs, stepPath+".successCriteria", i, false)...)
			issues = append(issues, checkStepsRef(c.Context, wf, inputs, stepPath+".successCriteria.context", i, false)...)
		}
		for ai, a := range step.OnSuccess {
			if a.Inherited {
				continue
			}
			if a.Reference != "" {
				// Unresolved reusable entry: the action never runs, so only
				// the reference problem is worth reporting.
				issues = append(issues, checkComponentRef(a.Reference, "successActions", comps.SuccessActions, fmt.Sprintf("%s.onSuccess[%d]", stepPath, ai))...)
				continue
			}
			issues = append(issues, checkAction(a.Type, a.StepID, a.WorkflowID, a.Criteria, a.Parameters, wf, inputs, comps.Parameters, workflowIDs, sourceTypes, stepPath+".onSuccess["+a.Name+"]", i)...)
		}
		for ai, a := range step.OnFailure {
			if a.Inherited {
				continue
			}
			if a.Reference != "" {
				issues = append(issues, checkComponentRef(a.Reference, "failureActions", comps.FailureActions, fmt.Sprintf("%s.onFailure[%d]", stepPath, ai))...)
				continue
			}
			issues = append(issues, checkAction(a.Type, a.StepID, a.WorkflowID, a.Criteria, a.Parameters, wf, inputs, comps.Parameters, workflowIDs, sourceTypes, stepPath+".onFailure["+a.Name+"]", i)...)
		}
	}
	return issues
}

// checkStepDependsOn validates one step-level dependsOn entry. Per the
// spec it is a stepId of the current workflow,
// $workflows.<workflowId>.steps.<stepId> for another workflow of this
// document, or $sourceDescriptions.<name>.<workflowId>.steps.<stepId>
// for a workflow of another Arazzo document.
func checkStepDependsOn(dep, selfID string, wf *model.Workflow, doc *model.ArazzoDocument, sourceTypes map[string]string, path string) []Issue {
	issue := func(format string, args ...any) []Issue {
		return []Issue{{Severity: SeverityError, Path: path, Message: fmt.Sprintf(format, args...)}}
	}
	if !strings.HasPrefix(dep, "$") {
		if dep == selfID {
			return issue("step %q cannot depend on itself", dep)
		}
		if _, step := findStep(wf, dep); step == nil {
			return issue("step %q does not exist in this workflow", dep)
		}
		return nil
	}
	if rest, ok := strings.CutPrefix(dep, "$workflows."); ok {
		wfID, stepID, found := strings.Cut(rest, ".steps.")
		if !found || wfID == "" || stepID == "" {
			return issue("malformed dependsOn reference %q: expected $workflows.<workflowId>.steps.<stepId>", dep)
		}
		if wfID == wf.WorkflowID {
			if stepID == selfID {
				return issue("step %q cannot depend on itself", stepID)
			}
			// Spec: a step of the current workflow is named by its stepId directly.
			if _, step := findStep(wf, stepID); step != nil {
				return []Issue{{Severity: SeverityWarning, Path: path, Message: fmt.Sprintf("dependsOn reference %q names a step of the current workflow: use the stepId %q directly", dep, stepID)}}
			}
		}
		for i := range doc.Workflows {
			if doc.Workflows[i].WorkflowID != wfID {
				continue
			}
			if _, step := findStep(&doc.Workflows[i], stepID); step == nil {
				return issue("dependsOn reference %q: step %q does not exist in workflow %q", dep, stepID, wfID)
			}
			return nil
		}
		return issue("dependsOn reference %q: workflow %q does not exist in this document", dep, wfID)
	}
	if rest, ok := strings.CutPrefix(dep, "$sourceDescriptions."); ok {
		name, target, found := strings.Cut(rest, ".")
		wfID, stepID, hasStep := strings.Cut(target, ".steps.")
		if !found || name == "" || !hasStep || wfID == "" || stepID == "" {
			return issue("malformed dependsOn reference %q: expected $sourceDescriptions.<name>.<workflowId>.steps.<stepId>", dep)
		}
		if msg := sourceWorkflowProblem("dependsOn", dep, name, sourceTypes); msg != "" {
			return issue("%s", msg)
		}
		return nil
	}
	return issue("malformed dependsOn reference %q: expected a stepId, $workflows.<workflowId>.steps.<stepId> or $sourceDescriptions.<name>.<workflowId>.steps.<stepId>", dep)
}

// checkAsyncFields warns about AsyncAPI step fields that cannot apply:
// per the spec, action is "only applicable for asyncapi steps" and
// correlationId "only applicable to asyncapi steps with action receive".
// A missing action is warned on operationId steps only: the published 1.1
// schema rejects action next to operationPath (OAI#657).
func checkAsyncFields(step model.Step, sources []model.SourceDescription, path string) []Issue {
	var issues []Issue
	if step.Action == "" && step.OperationID != "" && stepTargetType(step, sources) == "an asyncapi source" {
		issues = append(issues, Issue{
			Severity: SeverityWarning,
			Path:     path + ".action",
			Message:  "action is missing on a step targeting an asyncapi source operation",
		})
	}
	if step.Action != "" {
		if typ := stepTargetType(step, sources); typ != "" && typ != "an asyncapi source" {
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path + ".action",
				Message:  fmt.Sprintf("action only applies to steps on an asyncapi source, not %s", typ),
			})
		}
	}
	if step.CorrelationID != "" && step.Action != "receive" {
		issues = append(issues, Issue{
			Severity: SeverityWarning,
			Path:     path + ".correlationId",
			Message:  "correlationId only applies to steps with action: receive",
		})
	}
	return issues
}

// stepTargetType names what a step calls: the type of the source its
// operation reference lands on ("openapi" when omitted), "a workflow",
// or "" when the source cannot be told (other passes report that).
// A typed source reads as "an <type> source".
func stepTargetType(step model.Step, sources []model.SourceDescription) string {
	var name string
	switch {
	case step.ChannelPath != "":
		return "an asyncapi source"
	case step.WorkflowID != "":
		return "a workflow"
	case step.OperationID != "":
		source, _, qualified := parseOperationRef(step.OperationID)
		if !qualified {
			source, _ = shortOperationSource(sources)
		}
		name = source
	case step.OperationPath != "":
		name, _, _ = oasresolver.SplitOperationPath(step.OperationPath)
	}
	for _, s := range sources {
		if s.Name == name && name != "" {
			return "an " + EscapeControl(typeOrDefault(s.Type)) + " source"
		}
	}
	return ""
}

// checkAction validates an action's transition target and criteria.
// Per the spec, an action stepId MUST be within the current workflow;
// a workflowId references a workflow of this document, or another
// document via the $sourceDescriptions.<name>.<workflowId> form; both
// are only relevant when the type is goto or retry.
func checkAction(typ, stepID, workflowID string, criteria []model.SuccessCriterion, params []model.Parameter, wf *model.Workflow, inputs map[string]bool, components map[string]model.Parameter, workflowIDs map[string]bool, sourceTypes map[string]string, path string, stepIndex int) []Issue {
	var issues []Issue
	targetRelevant := typ == "goto" || typ == "retry"
	if stepID != "" && workflowID != "" {
		// The embedded schemas enforce this oneOf for goto only.
		issues = append(issues, Issue{
			Severity: SeverityError,
			Path:     path,
			Message:  "stepId and workflowId are mutually exclusive",
		})
	}
	if stepID != "" {
		if !targetRelevant {
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path,
				Message:  fmt.Sprintf("stepId has no effect when type is %q", typ),
			})
		} else if _, step := findStep(wf, stepID); step == nil {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path,
				Message:  fmt.Sprintf("target step %q does not exist in this workflow", stepID),
			})
		}
	}
	if workflowID != "" {
		if !targetRelevant {
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path,
				Message:  fmt.Sprintf("workflowId has no effect when type is %q", typ),
			})
		} else {
			issues = append(issues, checkWorkflowRef(workflowID, workflowIDs, sourceTypes, path)...)
		}
	}
	// Action criteria evaluate after the step has run, so the current
	// step's outputs are in scope. A workflow-level action (stepIndex -1)
	// applies to every step, so any declared step may be referenced.
	for _, c := range criteria {
		issues = append(issues, checkStepsRef(c.Condition, wf, inputs, path+".criteria", stepIndex, true)...)
		issues = append(issues, checkStepsRef(c.Context, wf, inputs, path+".criteria.context", stepIndex, true)...)
	}
	for pi, p := range params {
		if p.Reference != "" {
			issues = append(issues, checkComponentRef(p.Reference, "parameters", components, fmt.Sprintf("%s.parameters[%d]", path, pi))...)
			continue
		}
		switch {
		case p.In != "" && p.Component != "":
			// A shared component may also serve steps, where in is required.
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path + ".parameters." + p.Name,
				Message:  fmt.Sprintf("parameter %q comes from component %q, whose in field an action parameter must not use", p.Name, p.Component),
			})
		case p.In != "":
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path + ".parameters." + p.Name,
				Message:  fmt.Sprintf("parameter %q of an action must not use the in field", p.Name),
			})
		}
		issues = append(issues, checkStepsRefInValue(p.Value, wf, inputs, path+".parameters."+p.Name, stepIndex, true)...)
	}
	issues = append(issues, checkDuplicateParameters(params, path+".parameters")...)
	return issues
}

// checkDuplicateParameters enforces "The list MUST NOT include duplicate
// parameters": a parameter is unique by name and in, header names being
// case-insensitive (RFC 9110). Unresolved references are reported apart.
func checkDuplicateParameters(params []model.Parameter, path string) []Issue {
	var issues []Issue
	seen := make(map[[2]string]bool, len(params))
	for _, p := range params {
		if p.Reference != "" {
			continue
		}
		key := [2]string{p.In, p.Name}
		if p.In == "header" {
			key[1] = strings.ToLower(p.Name)
		}
		if seen[key] {
			msg := fmt.Sprintf("duplicate parameter %q", p.Name)
			if p.In != "" {
				msg += fmt.Sprintf(" (in: %q)", p.In)
			}
			issues = append(issues, Issue{Severity: SeverityError, Path: path, Message: msg})
		}
		seen[key] = true
	}
	return issues
}

// declaredInputs returns the top-level property names of the workflow
// inputs schema, inline or behind '#/components/inputs/<name>': an empty
// set without inputs, nil when the names cannot be told (unresolved or
// composed schema, no properties).
func declaredInputs(wf *model.Workflow, components map[string]any) map[string]bool {
	if !wf.InputsDeclared {
		return map[string]bool{}
	}
	schema, _ := wf.InputsSchema.(map[string]any)
	if ref, isRef := schema["$ref"].(string); isRef && schema["properties"] == nil {
		name, local := strings.CutPrefix(ref, "#/components/inputs/")
		if !local {
			return nil
		}
		schema, _ = components[name].(map[string]any)
	}
	props, ok := schema["properties"].(map[string]any)
	if !ok {
		return nil
	}
	// Composed schemas may declare more names than properties lists.
	for _, keyword := range []string{"$ref", "allOf", "oneOf", "anyOf", "patternProperties", "dependentSchemas", "if"} {
		if _, composed := schema[keyword]; composed {
			return nil
		}
	}
	names := make(map[string]bool, len(props))
	for name := range props {
		names[name] = true
	}
	return names
}

var inputsRefRe = regexp.MustCompile(`\$inputs\.([A-Za-z0-9_.\-]+)`)

// checkInputsRefs warns on each $inputs.<name> the declared inputs lack.
// The spec puts no MUST on it, hence a warning. A dotted name is accepted
// when its first segment is declared: nested properties are referenced
// that way across the tool.
func checkInputsRefs(expr string, inputs map[string]bool, path string) []Issue {
	if inputs == nil {
		return nil
	}
	var issues []Issue
	for _, m := range inputsRefRe.FindAllStringSubmatch(expr, -1) {
		name := strings.TrimRight(m[1], ".")
		first, _, _ := strings.Cut(name, ".")
		if name == "" || inputs[name] || inputs[first] {
			continue
		}
		issues = append(issues, Issue{
			Severity: SeverityWarning,
			Path:     path,
			Message:  fmt.Sprintf("reference $inputs.%s: input %q is not declared in the workflow inputs", name, name),
		})
	}
	return issues
}

// checkWorkflowRef validates a workflowId reference (an action target or
// a workflow-invoking step): a plain id must name a workflow of this
// document, and the $sourceDescriptions.<name>.<workflowId> form must be
// well-formed and name a declared source description (the referenced
// document itself is not loaded).
func checkWorkflowRef(workflowID string, workflowIDs map[string]bool, sourceTypes map[string]string, path string) []Issue {
	switch {
	case strings.HasPrefix(workflowID, "$sourceDescriptions."):
		rest := strings.TrimPrefix(workflowID, "$sourceDescriptions.")
		name, target, found := strings.Cut(rest, ".")
		if !found || name == "" || target == "" {
			return []Issue{{
				Severity: SeverityError,
				Path:     path,
				Message:  fmt.Sprintf("malformed workflowId reference %q: expected $sourceDescriptions.<name>.<workflowId>", workflowID),
			}}
		}
		if msg := sourceWorkflowProblem("workflowId", workflowID, name, sourceTypes); msg != "" {
			return []Issue{{Severity: SeverityError, Path: path, Message: msg}}
		}
	case !workflowIDs[workflowID]:
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("target workflow %q does not exist in this document", workflowID),
		}}
	}
	return nil
}

// sourceWorkflowProblem explains why a $sourceDescriptions.<name> workflow
// reference cannot hold, or returns "": the source must be declared and,
// per the spec, workflows live in an `arazzo` type source. An omitted
// type is not flagged, the field being optional.
func sourceWorkflowProblem(field, ref, name string, sourceTypes map[string]string) string {
	typ, declared := sourceTypes[name]
	switch {
	case !declared:
		return fmt.Sprintf("%s reference %q: source description %q does not exist", field, ref, name)
	case typ != "" && typ != "arazzo":
		return fmt.Sprintf("%s reference %q: source description %q is of type %q; workflows live in an arazzo source", field, ref, name, typ)
	}
	return ""
}

// warnDefaultActionStepsRefs applies warnDefaultStepsRef to the
// criteria and parameter values of a workflow-level action.
func warnDefaultActionStepsRefs(criteria []model.SuccessCriterion, params []model.Parameter, path string) []Issue {
	var issues []Issue
	for _, c := range criteria {
		issues = append(issues, warnDefaultStepsRef(c.Condition, path+".criteria")...)
		issues = append(issues, warnDefaultStepsRef(c.Context, path+".criteria.context")...)
	}
	for _, p := range params {
		issues = append(issues, warnDefaultStepsRef(p.Value, path+".parameters."+p.Name)...)
	}
	return issues
}

// warnDefaultStepsRef warns when a workflow-level default carries a
// $steps reference: the default applies to every step, including the
// referenced step itself and the ones that run before it, where the
// output does not exist yet. Existence and output checks still run via
// checkStepsRef; this only surfaces the ordering hazard.
func warnDefaultStepsRef(value any, path string) []Issue {
	var issues []Issue
	for _, s := range stringsIn(value) {
		for _, ref := range stepsRefs(s) {
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path,
				Message:  fmt.Sprintf("workflow-level default references $steps.%s.outputs.%s, which does not exist yet for steps running before %q", ref.step, strings.TrimRight(ref.output, "."), ref.step),
			})
		}
	}
	return issues
}

// stringsIn lists the strings of a parsed YAML value, nested ones included.
func stringsIn(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case map[string]any:
		var out []string
		for _, k := range slices.Sorted(maps.Keys(t)) {
			out = append(out, stringsIn(t[k])...)
		}
		return out
	case []any:
		var out []string
		for _, val := range t {
			out = append(out, stringsIn(val)...)
		}
		return out
	}
	return nil
}

type stepsRef struct{ step, output string }

// stepsRefRe finds the name run after `$steps.`; stepsRefs splits it.
var stepsRefRe = regexp.MustCompile(`\$steps\.([A-Za-z0-9_.\-]+)`)

// stepsRefs finds the `$steps.<stepId>.outputs.<name>` references in s.
// Names may contain dots (stepId has no pattern in either schema, output
// names allow them), so the split is on ".outputs.". The output keeps
// trailing dots: whether they belong to the name or to the prose around
// it depends on what the step declares (see checkStepsRef).
func stepsRefs(s string) []stepsRef {
	var refs []stepsRef
	for _, m := range stepsRefRe.FindAllStringSubmatch(s, -1) {
		if step, out, ok := strings.Cut(m[1], ".outputs."); ok && step != "" && strings.Trim(out, ".") != "" {
			refs = append(refs, stepsRef{step, out})
		}
	}
	return refs
}

// checkStepsRef inspects a single string for `$steps.X.outputs.Y` refs.
// stepIndex is the index of the step holding the expression, -1 for the
// workflow itself (any step may then be referenced). Refs point at
// earlier steps, or at the holding step too when the expression is
// evaluated after it ran. A later step is only a warning when a goto or
// retry can run it before the holding step.
func checkStepsRef(expr string, wf *model.Workflow, inputs map[string]bool, path string, stepIndex int, after bool) []Issue {
	if expr == "" {
		return nil
	}
	issues := checkInputsRefs(expr, inputs, path)
	for _, ref := range stepsRefs(expr) {
		targetStep, targetOutput := ref.step, ref.output
		idx, step := findStep(wf, targetStep)
		if step == nil || !hasOutput(step, targetOutput) {
			// Trailing dots then end the sentence, not the name.
			targetOutput = strings.TrimRight(targetOutput, ".")
		}
		if step == nil {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path,
				Message:  fmt.Sprintf("reference $steps.%s.outputs.%s: step %q does not exist", targetStep, targetOutput, targetStep),
			})
			continue
		}
		if stepIndex >= 0 && (idx > stepIndex || idx == stepIndex && !after) {
			if !runsBefore(wf, idx, stepIndex) {
				issues = append(issues, Issue{
					Severity: SeverityError,
					Path:     path,
					Message:  fmt.Sprintf("reference $steps.%s.outputs.%s: step %q is not declared before this one", targetStep, targetOutput, targetStep),
				})
				continue
			}
			issues = append(issues, Issue{
				Severity: SeverityWarning,
				Path:     path,
				Message:  fmt.Sprintf("reference $steps.%s.outputs.%s: step %q is declared after this one, so its output exists only on paths where a goto or retry runs it first", targetStep, targetOutput, targetStep),
			})
		}
		if !hasOutput(step, targetOutput) {
			msg := fmt.Sprintf("reference $steps.%s.outputs.%s: step %q does not declare output %q", targetStep, targetOutput, targetStep, targetOutput)
			// Dots are legal in output names, so "o.f" is one name; when
			// only its first segment is declared the author probably
			// meant a #/<json-pointer> sub-access.
			if first, rest, found := strings.Cut(targetOutput, "."); found && hasOutput(step, first) {
				msg += fmt.Sprintf("\n\thint: to point into output %q, use $steps.%s.outputs.%s#/%s", first, targetStep, first, strings.ReplaceAll(rest, ".", "/"))
			}
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     path,
				Message:  msg,
			})
		}
	}
	return issues
}

func checkStepsRefInValue(v any, wf *model.Workflow, inputs map[string]bool, path string, stepIndex int, after bool) []Issue {
	switch t := v.(type) {
	case string:
		return checkStepsRef(t, wf, inputs, path, stepIndex, after)
	case map[string]any:
		var out []Issue
		for _, k := range slices.Sorted(maps.Keys(t)) {
			out = append(out, checkStepsRefInValue(t[k], wf, inputs, path+"."+k, stepIndex, after)...)
		}
		return out
	case []any:
		var out []Issue
		for i, val := range t {
			out = append(out, checkStepsRefInValue(val, wf, inputs, fmt.Sprintf("%s[%d]", path, i), stepIndex, after)...)
		}
		return out
	}
	return nil
}

// runsBefore reports whether step `to` can run after step `from`: steps
// fall through in declaration order (Workflow `steps` is an ordered
// list) and an action's stepId transfers control to that step.
func runsBefore(wf *model.Workflow, from, to int) bool {
	seen := make([]bool, len(wf.Steps))
	queue := []int{from}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		next := []int{i + 1}
		for _, a := range wf.Steps[i].OnSuccess {
			next = append(next, actionTarget(wf, a.Type, a.StepID))
		}
		for _, a := range wf.Steps[i].OnFailure {
			next = append(next, actionTarget(wf, a.Type, a.StepID))
		}
		for _, n := range next {
			if n < 0 || n >= len(wf.Steps) || seen[n] {
				continue
			}
			if n == to {
				return true
			}
			seen[n] = true
			queue = append(queue, n)
		}
	}
	return false
}

func actionTarget(wf *model.Workflow, typ, stepID string) int {
	if (typ != "goto" && typ != "retry") || stepID == "" {
		return -1
	}
	idx, _ := findStep(wf, stepID)
	return idx
}

func findStep(wf *model.Workflow, stepID string) (int, *model.Step) {
	for i := range wf.Steps {
		if wf.Steps[i].StepID == stepID {
			return i, &wf.Steps[i]
		}
	}
	return -1, nil
}

func hasOutput(step *model.Step, name string) bool {
	for _, o := range step.Outputs {
		if o.Name == name {
			return true
		}
	}
	return false
}
