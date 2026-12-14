// Package mcpgen describes Arazzo workflows as MCP tool definitions.
package mcpgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

const componentInputsPrefix = "#/components/inputs/"

// toolNamePattern is the MCP tools spec recommendation: 1 to 128 ASCII
// letters, digits, underscores, hyphens and dots.
var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

type tool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"inputSchema"`
}

type toolsList struct {
	Tools []tool `json:"tools"`
}

// Generate returns the workflows as a JSON MCP tools/list result, plus
// the warnings to print on stderr.
func Generate(doc *model.ArazzoDocument, workflows []model.Workflow) ([]byte, []string, error) {
	var warnings []string
	seen := make(map[string]bool, len(workflows))
	list := toolsList{Tools: make([]tool, 0, len(workflows))}
	inlinedNodes := 0
	for _, wf := range workflows {
		if !toolNamePattern.MatchString(wf.WorkflowID) {
			warnings = append(warnings, fmt.Sprintf("workflowId %q is not a recommended MCP tool name (1 to 128 characters among A-Z, a-z, 0-9, _, - and .)", wf.WorkflowID))
		}
		if seen[wf.WorkflowID] {
			warnings = append(warnings, fmt.Sprintf("workflowId %q is used by more than one workflow, MCP tool names should be unique", wf.WorkflowID))
		}
		seen[wf.WorkflowID] = true

		r := resolver{workflowID: wf.WorkflowID, components: doc.Components.Inputs, active: map[string]bool{}, nodes: &inlinedNodes}
		list.Tools = append(list.Tools, tool{
			Name:        wf.WorkflowID,
			Title:       wf.Summary,
			Description: description(wf),
			InputSchema: r.inputSchema(wf.InputsSchema),
		})
		warnings = append(warnings, r.warnings...)
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(list); err != nil {
		return nil, warnings, fmt.Errorf("encode MCP tools: %w", err)
	}
	return buf.Bytes(), warnings, nil
}

// description appends the output names: without an outputSchema, it is
// the only place an agent learns what the workflow returns.
func description(wf model.Workflow) string {
	desc := strings.TrimRightFunc(wf.Description, unicode.IsSpace)
	if len(wf.Outputs) == 0 {
		return desc
	}
	names := make([]string, 0, len(wf.Outputs))
	for _, o := range wf.Outputs {
		names = append(names, o.Name)
	}
	outputs := "Outputs: " + strings.Join(names, ", ")
	if desc == "" {
		return outputs
	}
	return desc + "\n\n" + outputs
}

// maxInlinedNodes bounds the schema nodes a whole document may expand
// to: components referring to each other twice per level double the
// output at every level, and many workflows can share such a chain, so
// a few KB of YAML could otherwise write gigabytes.
const maxInlinedNodes = 10_000

// valueKeywords hold instance values (JSON Schema 2020-12 validation
// and meta-data vocabularies), so a $ref object under them is data.
var valueKeywords = map[string]bool{"default": true, "const": true, "enum": true, "examples": true}

// schemaMapKeywords map names to schemas, so their keys are names, not
// keywords.
var schemaMapKeywords = map[string]bool{"properties": true, "patternProperties": true, "$defs": true, "dependentSchemas": true}

type resolver struct {
	workflowID   string
	components   map[string]any
	active       map[string]bool
	nodes        *int
	budgetWarned bool
	warnings     []string
}

func (r *resolver) inputSchema(schema any) any {
	if schema == nil {
		return map[string]any{"type": "object", "additionalProperties": false}
	}
	resolved, ok := r.resolve(schema, false).(map[string]any)
	if !ok {
		r.warn("inputs is not a JSON Schema object, the tool accepts no arguments")
		return map[string]any{"type": "object", "additionalProperties": false}
	}
	return resolved
}

// resolve returns a copy of v with every `#/components/inputs/<name>`
// reference inlined, so the model is never mutated. namedSchemas marks
// a map whose keys are names (under properties...) rather than keywords.
// Keys are walked in order to keep the warnings deterministic.
func (r *resolver) resolve(v any, namedSchemas bool) any {
	*r.nodes++
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = r.resolve(item, false)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for _, k := range slices.Sorted(maps.Keys(v)) {
			switch {
			case namedSchemas:
				out[k] = r.resolve(v[k], false)
			case valueKeywords[k]:
				out[k] = v[k]
			case k != "$ref":
				out[k] = r.resolve(v[k], schemaMapKeywords[k])
			}
		}
		if namedSchemas {
			return out
		}
		ref, isString := v["$ref"].(string)
		if !isString {
			if raw, hasRef := v["$ref"]; hasRef {
				out["$ref"] = raw
			}
			return out
		}
		target, ok := r.inline(ref)
		switch {
		case !ok:
			out["$ref"] = ref
		case len(out) == 0:
			return target
		default:
			// JSON Schema 2020-12 applies a $ref next to its siblings,
			// which allOf keeps once the $ref is gone.
			allOf, _ := out["allOf"].([]any)
			out["allOf"] = append(append([]any{}, allOf...), target)
		}
		return out
	}
	return v
}

func (r *resolver) inline(ref string) (any, bool) {
	name, local := strings.CutPrefix(ref, componentInputsPrefix)
	if !local {
		r.warn(fmt.Sprintf("$ref %q is kept as is, only %s<name> references are inlined", ref, componentInputsPrefix))
		return nil, false
	}
	// Component names exclude both characters, so either one means a
	// sub-pointer or an escaped name that cannot match.
	if strings.ContainsAny(name, "/~") {
		r.warn(fmt.Sprintf("$ref %q is kept as is, only whole-component references are inlined", ref))
		return nil, false
	}
	component, found := r.components[name]
	if !found {
		r.warn(fmt.Sprintf("$ref %q is kept as is, the component does not exist", ref))
		return nil, false
	}
	if r.active[name] {
		r.warn(fmt.Sprintf("$ref %q is kept as is, it refers back to itself", ref))
		return nil, false
	}
	if *r.nodes >= maxInlinedNodes {
		if !r.budgetWarned {
			r.budgetWarned = true
			r.warn(fmt.Sprintf("the document's inputs expand past %d schema nodes, the remaining $ref are kept as is", maxInlinedNodes))
		}
		return nil, false
	}
	r.active[name] = true
	defer delete(r.active, name)
	return r.resolve(component, false), true
}

func (r *resolver) warn(msg string) {
	r.warnings = append(r.warnings, fmt.Sprintf("workflow %q: %s", r.workflowID, msg))
}
