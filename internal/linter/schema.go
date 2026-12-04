// Schema validation pass, runs the official Arazzo JSON Schema against
// the raw YAML document. This catches the bulk of structural errors
// (types, required fields, enums, formats) without us having to
// hand-roll equivalent Go rules.
//
// Both official schemas published by the OAI are embedded:
//   - 1.0.x: https://spec.openapis.org/arazzo/1.0/schema/2025-10-15
//   - 1.1.x: https://spec.openapis.org/arazzo/1.1/schema/2026-04-15
//
// Documents declaring an `arazzo` version starting with "1.1." validate
// against the 1.1 schema; 1.0.x documents (and documents with a missing
// or unrecognized version) validate against the 1.0 schema.
//
// The 1.0 schema is used unmodified. The 1.1 schema receives a small,
// documented set of load-time overrides for upstream OAI schema bugs
// where the published schema is stricter than the 1.1 specification text
// (see patchArazzo11Schema and docs/SPEC_COMPLIANCE.md).

package linter

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

//go:embed schemas/arazzo-1.0.json
var arazzo10SchemaJSON []byte

//go:embed schemas/arazzo-1.1.json
var arazzo11SchemaJSON []byte

const (
	arazzo10SchemaURL = "https://spec.openapis.org/arazzo/1.0/schema/2025-10-15"
	arazzo11SchemaURL = "https://spec.openapis.org/arazzo/1.1/schema/2026-04-15"
)

var (
	compiled10Schema     *jsonschema.Schema
	compiled10SchemaOnce sync.Once
	compiled10SchemaErr  error

	compiled11Schema     *jsonschema.Schema
	compiled11SchemaOnce sync.Once
	compiled11SchemaErr  error
)

func compileSchema(url string, raw []byte) (*jsonschema.Schema, error) {
	compiler := jsonschema.NewCompiler()
	if err := compiler.AddResource(url, strings.NewReader(string(raw))); err != nil {
		return nil, fmt.Errorf("adding arazzo schema: %w", err)
	}
	s, err := compiler.Compile(url)
	if err != nil {
		return nil, fmt.Errorf("compiling arazzo schema: %w", err)
	}
	return s, nil
}

func loadArazzo10Schema() (*jsonschema.Schema, error) {
	compiled10SchemaOnce.Do(func() {
		compiled10Schema, compiled10SchemaErr = compileSchema(arazzo10SchemaURL, arazzo10SchemaJSON)
	})
	return compiled10Schema, compiled10SchemaErr
}

func loadArazzo11Schema() (*jsonschema.Schema, error) {
	compiled11SchemaOnce.Do(func() {
		patched, err := patchArazzo11Schema(arazzo11SchemaJSON)
		if err != nil {
			compiled11SchemaErr = fmt.Errorf("patching arazzo 1.1 schema: %w", err)
			return
		}
		compiled11Schema, compiled11SchemaErr = compileSchema(arazzo11SchemaURL, patched)
	})
	return compiled11Schema, compiled11SchemaErr
}

// patchArazzo11Schema applies minimal overrides for upstream OAI 1.1
// schema bugs where the published schema rejects spec-valid documents.
// Each override is tracked in docs/SPEC_COMPLIANCE.md so it can be
// dropped once the upstream schema fix lands.
func patchArazzo11Schema(raw []byte) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	defs, _ := doc["$defs"].(map[string]any)
	if defs == nil {
		return nil, fmt.Errorf("schema is missing $defs")
	}

	// OAI/Arazzo-Specification#558: expression-type-object marks `version`
	// required even though the spec text makes it optional with a
	// type-based default.
	exprType, _ := defs["expression-type-object"].(map[string]any)
	if exprType == nil {
		return nil, fmt.Errorf("schema is missing $defs.expression-type-object")
	}
	exprType["required"] = []any{"type"}

	// OAI/Arazzo-Specification#559: parameter-object.value dropped `object`
	// from the literal types when Selector Object was added. Use anyOf so
	// both plain objects and Selector Objects validate.
	if err := widenValueWithSelector(defs, "parameter-object"); err != nil {
		return nil, err
	}

	// OAI/Arazzo-Specification#612: payload-replacement-object.value only
	// allows string or Selector Object, while the spec allows Any literal,
	// runtime expression, or Selector Object.
	if err := widenValueWithSelector(defs, "payload-replacement-object"); err != nil {
		return nil, err
	}

	// Go's stdlib regexp (RE2, used by jsonschema/v5) does not support the
	// ECMA-262 negative lookahead `^(?!\$).+$` used by step-object-base's
	// dependsOn local-stepId branch. Rewrite it to the equivalent RE2 pattern.
	if err := patchDependsOnRE2Pattern(defs); err != nil {
		return nil, err
	}

	return json.Marshal(doc)
}

func patchDependsOnRE2Pattern(defs map[string]any) error {
	stepBase, _ := defs["step-object-base"].(map[string]any)
	props, _ := stepBase["properties"].(map[string]any)
	dependsOn, _ := props["dependsOn"].(map[string]any)
	items, _ := dependsOn["items"].(map[string]any)
	oneOf, _ := items["oneOf"].([]any)
	if len(oneOf) == 0 {
		return fmt.Errorf("schema is missing step-object-base.properties.dependsOn.items.oneOf")
	}
	first, _ := oneOf[0].(map[string]any)
	if first == nil || first["pattern"] != `^(?!\$).+$` {
		return nil
	}
	first["pattern"] = `^[^$\n].*$`
	return nil
}

// widenValueWithSelector replaces `$defs.<def>.properties.value`'s oneOf
// with an anyOf accepting any JSON value or a Selector Object.
func widenValueWithSelector(defs map[string]any, def string) error {
	obj, _ := defs[def].(map[string]any)
	props, _ := obj["properties"].(map[string]any)
	val, _ := props["value"].(map[string]any)
	if val == nil {
		return fmt.Errorf("schema is missing %s.properties.value", def)
	}
	delete(val, "oneOf")
	val["anyOf"] = []any{
		map[string]any{
			"type": []any{"string", "boolean", "object", "array", "number", "null"},
		},
		map[string]any{
			"$ref": "#/$defs/selector-object",
		},
	}
	return nil
}

func selectArazzoSchema(instance any) (*jsonschema.Schema, error) {
	if root, ok := instance.(map[string]any); ok {
		if ver, ok := root["arazzo"].(string); ok && strings.HasPrefix(ver, "1.1.") {
			return loadArazzo11Schema()
		}
	}
	return loadArazzo10Schema()
}

func lintSchema(raw []byte) []Issue {
	if len(raw) == 0 {
		return nil
	}
	instance, err := yamlToJSONValue(raw)
	if err != nil {
		return []Issue{{
			Severity: SeverityError,
			Path:     "<document>",
			Message:  fmt.Sprintf("invalid YAML: %s", err),
		}}
	}
	schema, err := selectArazzoSchema(instance)
	if err != nil {
		return []Issue{{
			Severity: SeverityError,
			Path:     "<schema>",
			Message:  err.Error(),
		}}
	}
	if err := schema.Validate(instance); err != nil {
		return collectSchemaIssues(err)
	}
	return nil
}

// yamlToJSONValue decodes a YAML document into a JSON-compatible
// interface{} tree. yaml.v3 unmarshals mappings into map[string]any
// (unlike v2 which used map[interface{}]interface{}), so the result is
// directly accepted by jsonschema.Schema.Validate.
func yamlToJSONValue(raw []byte) (any, error) {
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return v, nil
}

func collectSchemaIssues(err error) []Issue {
	var root *jsonschema.ValidationError
	if !errors.As(err, &root) {
		return []Issue{{Severity: SeverityError, Path: "<schema>", Message: err.Error()}}
	}
	leaves := collectLeaves(root)
	seen := make(map[string]bool, len(leaves))
	out := make([]Issue, 0, len(leaves))
	for _, leaf := range leaves {
		path := jsonPointerToPath(leaf.InstanceLocation)
		msg := humanMessage(leaf)
		key := path + "|" + msg
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Issue{
			Severity: SeverityError,
			Path:     path,
			Message:  msg,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// collectLeaves walks the ValidationError tree and returns the deepest
// nodes. Intermediate nodes carry redundant "doesn't match X" wrappers
// that don't help the user.
func collectLeaves(e *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(e.Causes) == 0 {
		return []*jsonschema.ValidationError{e}
	}
	var out []*jsonschema.ValidationError
	for _, c := range e.Causes {
		out = append(out, collectLeaves(c)...)
	}
	return out
}

// jsonPointerToPath turns a JSON Pointer like
// "/workflows/0/steps/2/operationId" into the user-friendly
// "workflows[0].steps[2].operationId".
func jsonPointerToPath(ptr string) string {
	if ptr == "" || ptr == "/" {
		return "<root>"
	}
	parts := strings.Split(strings.TrimPrefix(ptr, "/"), "/")
	var b strings.Builder
	for _, p := range parts {
		p = strings.ReplaceAll(p, "~1", "/")
		p = strings.ReplaceAll(p, "~0", "~")
		if isAllDigits(p) {
			b.WriteString("[")
			b.WriteString(p)
			b.WriteString("]")
			continue
		}
		if b.Len() > 0 {
			b.WriteString(".")
		}
		b.WriteString(p)
	}
	return b.String()
}

func isAllDigits(s string) bool {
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

// humanMessage rewrites a few jsonschema messages into friendlier wording.
func humanMessage(e *jsonschema.ValidationError) string {
	msg := e.Message
	switch {
	case strings.HasPrefix(msg, "missing properties:"):
		return "missing required field" + strings.TrimPrefix(msg, "missing properties:")
	case strings.HasPrefix(msg, "does not match pattern"):
		return strings.Replace(msg, "does not match pattern", "value does not match expected pattern", 1)
	case strings.HasPrefix(msg, "expected"):
		return msg // "expected string, but got integer" is already clear
	}
	return msg
}
