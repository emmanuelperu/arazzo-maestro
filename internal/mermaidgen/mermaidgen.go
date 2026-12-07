// Package mermaidgen renders an Arazzo workflow as a Mermaid flowchart.
//
// Mermaid is a text DSL rendered client-side (GitHub, mermaid.js, IDEs),
// so generation is pure string building with no dependency and no
// rendering step, which keeps it aligned with the project's
// offline-first and eco-design rules.
//
// Mapping (top-down flowchart). Success paths are solid edges, failure
// paths are dotted, so the two read apart at a glance:
//
//	workflow start             -> a [Start] stadium node
//	each step                  -> a box "NN stepId" plus its target:
//	                              operationId, the method+path decoded
//	                              from operationPath, or the invoked
//	                              workflow id
//	step with no onSuccess      -> solid edge to the next step (last -> [End])
//	onSuccess goto              -> solid edge to the target step
//	onSuccess goto <workflow>   -> solid edge to a subroutine node
//	onSuccess end               -> solid edge to [End]
//	onFailure goto / end        -> dotted "on failure" edge
//	onFailure retry             -> dotted self-loop "retry xN", or a
//	                              dotted edge to the step or workflow
//	                              run before the retry
//
// An unconditional onSuccess action replaces the implicit "continue to
// the next step", matching the Arazzo control-flow semantics; actions
// that all carry criteria keep it, since none may match. Step criteria
// are not put on edge labels, the labels stay fixed safe strings.
package mermaidgen

import (
	"fmt"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// Reserved node ids for the workflow terminals. Step nodes are "s0",
// "s1", ... and external-workflow nodes are "wf0", "wf1", ..., neither
// of which can collide with these.
const (
	startNode = "wfStart"
	endNode   = "wfEnd"
)

// Generate returns the Mermaid flowchart source for a single workflow.
// The output is raw Mermaid text (no ``` fence) so it can be written to a
// .mmd file or wrapped in a fenced block by the caller.
func Generate(wf model.Workflow) string {
	f := &flowchart{
		nodeOf: make(map[string]string, len(wf.Steps)),
		ext:    make(map[string]string),
	}
	for i, step := range wf.Steps {
		f.nodeOf[step.StepID] = fmt.Sprintf("s%d", i)
	}

	f.line("flowchart TD")
	f.declareNodes(wf.Steps)
	f.edges(wf.Steps)
	return f.b.String()
}

// flowchart accumulates the diagram source and the lookup state shared
// across the build steps.
type flowchart struct {
	b      strings.Builder
	nodeOf map[string]string // stepId -> node id
	ext    map[string]string // workflowId -> declared external node id
}

func (f *flowchart) line(s string) {
	f.b.WriteString(s + "\n")
}

func (f *flowchart) declareNodes(steps []model.Step) {
	f.line("  " + startNode + "([Start])")
	for i, step := range steps {
		label := fmt.Sprintf("%02d %s", i+1, escape(step.StepID))
		var target string
		switch {
		case step.OperationID != "":
			target = step.OperationID
		case step.OperationPath != "":
			if method, path, ok := oasresolver.OperationPathTarget(step.OperationPath); ok {
				target = method + " " + path
			} else {
				// Undecodable reference: show it raw, like the HTML renderer,
				// rather than hiding that the step targets an operation.
				target = step.OperationPath
			}
		case step.WorkflowID != "":
			target = "workflow: " + step.WorkflowID
		case step.ChannelPath != "":
			if _, channel, ok := oasresolver.ChannelPathTarget(step.ChannelPath); ok {
				target = "channel: " + channel
			} else {
				target = step.ChannelPath
			}
		}
		if step.Action != "" {
			target = strings.TrimSpace(step.Action + " " + target)
		}
		if target != "" {
			label += "<br/>" + escape(target)
		}
		f.line(fmt.Sprintf(`  s%d["%s"]`, i, label))
	}
	f.line("  " + endNode + "([End])")
}

// edges wires the entry edge, each step's success path (solid) and
// failure path (dotted).
func (f *flowchart) edges(steps []model.Step) {
	if len(steps) == 0 {
		f.solid(startNode, endNode)
		return
	}
	f.solid(startNode, "s0")

	for i, step := range steps {
		src := fmt.Sprintf("s%d", i)

		// Unresolved component references (Reference still set) carry no
		// drawable action; skipping them keeps the implicit "continue"
		// edge instead of turning the step into a dead end. Inherited
		// workflow-level actions draw their edge on every step but do not
		// replace the implicit continue: suppressing it on all steps at
		// once would disconnect the whole chain. Conditional actions keep
		// it too: when no criteria match, the step continues.
		hasOwnAction := false
		for _, a := range step.OnSuccess {
			if a.Reference != "" {
				continue
			}
			if !a.Inherited && len(a.Criteria) == 0 {
				hasOwnAction = true
			}
			if dst := f.target(a.Type, a.StepID, a.WorkflowID); dst != "" {
				f.solid(src, dst)
			}
		}
		if !hasOwnAction {
			// No own onSuccess action: implicit "continue". An own action
			// whose target is unknown draws no edge at all, a visible dead
			// end, never a continue flow the document does not declare.
			f.solid(src, f.next(i, len(steps)))
		}

		for _, a := range step.OnFailure {
			if a.Reference != "" {
				continue
			}
			if a.Type == "retry" {
				f.dotted(src, retryLabel(a), f.retryTarget(src, step.StepID, a))
				continue
			}
			f.dotted(src, "on failure", f.target(a.Type, a.StepID, a.WorkflowID))
		}
	}
}

// next is the node a step continues to when its success path is implicit:
// the following step, or End for the last one.
func (f *flowchart) next(i, total int) string {
	if i == total-1 {
		return endNode
	}
	return fmt.Sprintf("s%d", i+1)
}

// target resolves a goto/end action to its destination node id, or ""
// when the action has no drawable target (the edge is then skipped).
func (f *flowchart) target(typ, stepID, workflowID string) string {
	switch {
	case typ == "end":
		return endNode
	case workflowID != "":
		return f.declareExternal(workflowID)
	case stepID != "":
		return f.nodeOf[stepID] // "" when the id is unknown
	default:
		return ""
	}
}

// retryTarget resolves a retry action: an omitted or self-referential
// stepId retries the current step, a workflowId or another stepId runs
// that target first, and an unknown stepId draws no edge.
func (f *flowchart) retryTarget(currentNode, currentStepID string, a model.FailureAction) string {
	switch {
	case a.WorkflowID != "":
		return f.declareExternal(a.WorkflowID)
	case a.StepID == "" || a.StepID == currentStepID:
		return currentNode
	default:
		return f.nodeOf[a.StepID]
	}
}

// declareExternal emits a subroutine node for a goto to another workflow
// the first time it is seen and returns its node id.
func (f *flowchart) declareExternal(workflowID string) string {
	if id, done := f.ext[workflowID]; done {
		return id
	}
	id := fmt.Sprintf("wf%d", len(f.ext))
	f.line(fmt.Sprintf(`  %s[["%s"]]`, id, escape(workflowID)))
	f.ext[workflowID] = id
	return id
}

func (f *flowchart) solid(src, dst string) {
	if dst == "" {
		return
	}
	f.line(fmt.Sprintf("  %s --> %s", src, dst))
}

func (f *flowchart) dotted(src, label, dst string) {
	if dst == "" {
		return
	}
	f.line(fmt.Sprintf(`  %s -. "%s" .-> %s`, src, escape(label), dst))
}

func retryLabel(a model.FailureAction) string {
	limit := 1 // the spec default when retryLimit is absent
	if a.RetryLimitSet {
		limit = a.RetryLimit
	}
	label := fmt.Sprintf("retry x%d", limit)
	if a.RetryAfter > 0 {
		label += fmt.Sprintf(" after %gs", a.RetryAfter)
	}
	return label
}

// labelEscaper turns every character that is Mermaid or HTML syntax
// into a Mermaid entity code (decimal, decoded by Mermaid itself), so a
// label renders as literal text. Escaping "#" is safe because Replacer
// never rescans its own output.
var labelEscaper = strings.NewReplacer(
	"#", "#35;",
	`"`, "#34;",
	"&", "#38;",
	"<", "#60;",
	">", "#62;",
	"`", "#96;",
	"\r\n", " ",
	"\n", " ",
	"\r", " ",
	"\t", " ",
)

func escape(s string) string {
	return labelEscaper.Replace(s)
}
