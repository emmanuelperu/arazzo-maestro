// Schema validation pass, runs the official Arazzo JSON Schema against
// the raw YAML document. This catches the bulk of structural errors
// (types, required fields, enums, formats) without us having to
// hand-roll equivalent Go rules.
//
// Both official schemas are embedded verbatim as published by the OAI:
//   - 1.0.x: https://spec.openapis.org/arazzo/1.0/schema/2025-10-15
//   - 1.1.x: https://spec.openapis.org/arazzo/1.1/schema/2026-04-15
//
// The document's `arazzo` field picks the schema: 1.1.x gets the 1.1
// schema, anything else the 1.0 one (whose version pattern then reports
// an unsupported version). The 1.0 schema is used unmodified; the 1.1
// schema gets the load-time overrides of patchArazzo11Schema, each one
// listed in docs/SPEC_COMPLIANCE.md.

package linter

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

//go:embed schemas/arazzo-1.0.json
var arazzo10SchemaJSON []byte

//go:embed schemas/arazzo-1.1.json
var arazzo11SchemaJSON []byte

var (
	arazzo10Schema = lazySchema("https://spec.openapis.org/arazzo/1.0/schema/2025-10-15", arazzo10SchemaJSON, nil)
	arazzo11Schema = lazySchema("https://spec.openapis.org/arazzo/1.1/schema/2026-04-15", arazzo11SchemaJSON, patchArazzo11Schema)
)

// lazySchema compiles the schema on first use and caches the result.
func lazySchema(url string, raw []byte, patch func(map[string]any) error) func() (*jsonschema.Schema, error) {
	return sync.OnceValues(func() (*jsonschema.Schema, error) {
		if patch != nil {
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				return nil, err
			}
			if err := patch(doc); err != nil {
				return nil, fmt.Errorf("patching %s: %w", url, err)
			}
			var err error
			if raw, err = json.Marshal(doc); err != nil {
				return nil, err
			}
		}
		compiler := jsonschema.NewCompiler()
		if err := compiler.AddResource(url, bytes.NewReader(raw)); err != nil {
			return nil, fmt.Errorf("adding %s: %w", url, err)
		}
		return compiler.Compile(url)
	})
}

// patchArazzo11Schema applies the overrides the published 1.1 schema
// needs; each fails loudly if the schema no longer has the expected shape.
func patchArazzo11Schema(doc map[string]any) error {
	// The step dependsOn pattern `^(?!\$).+$` (not a runtime expression)
	// uses a lookahead, which Go's RE2 lacks; `^[^$\n].*$` matches the
	// same strings.
	oneOf, _ := dig(doc, "$defs", "step-object-base", "properties", "dependsOn", "items", "oneOf").([]any)
	if len(oneOf) == 0 {
		return errors.New("step-object-base dependsOn pattern not found")
	}
	local, _ := oneOf[0].(map[string]any)
	if local == nil || local["pattern"] != `^(?!\$).+$` {
		return errors.New("step-object-base dependsOn pattern not found")
	}
	local["pattern"] = `^[^$\n].*$`

	// The spec types both values as Any | {expression} | Selector Object,
	// but the schema drops `object` from parameter values (1.0 allowed it,
	// OAI/Arazzo-Specification#559) and every non-string literal from
	// replacement values (#612). The replacement is the upstream fix of
	// #612, not yet published.
	for _, def := range []string{"parameter-object", "payload-replacement-object"} {
		value, _ := dig(doc, "$defs", def, "properties", "value").(map[string]any)
		if value == nil || value["oneOf"] == nil {
			return fmt.Errorf("%s value oneOf not found", def)
		}
		delete(value, "oneOf")
		value["anyOf"] = []any{
			map[string]any{"type": []any{"string", "boolean", "object", "array", "number", "null"}},
			map[string]any{"$ref": "#/$defs/selector-object"},
		}
	}
	return nil
}

// dig walks nested JSON objects by key, nil when a key is missing.
func dig(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}

// schemaFor returns the schema matching the document's `arazzo` version.
func schemaFor(instance any) (*jsonschema.Schema, error) {
	if root, ok := instance.(map[string]any); ok {
		if v, ok := root["arazzo"].(string); ok && strings.HasPrefix(v, "1.1.") {
			return arazzo11Schema()
		}
	}
	return arazzo10Schema()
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
	issues := replaceNonFinite(instance, "")
	schema, err := schemaFor(instance)
	if err != nil {
		return []Issue{{
			Severity: SeverityError,
			Path:     "<schema>",
			Message:  err.Error(),
		}}
	}
	if err := schema.Validate(instance); err != nil {
		issues = append(issues, collectSchemaIssues(err)...)
	}
	return issues
}

// replaceNonFinite reports every YAML .inf or .nan and sets it to 0 in
// place: JSON has no such number and the validator panics on one.
func replaceNonFinite(v any, path string) []Issue {
	var issues []Issue
	check := func(val any, at string, set func(any)) {
		if f, ok := val.(float64); ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     at,
				Message:  fmt.Sprintf("non-finite number %v: JSON and the Arazzo schema only allow finite numbers", f),
			})
			set(0.0)
			return
		}
		issues = append(issues, replaceNonFinite(val, at)...)
	}
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			at := k
			if path != "" {
				at = path + "." + k
			}
			check(t[k], at, func(z any) { t[k] = z })
		}
	case []any:
		for i := range t {
			check(t[i], fmt.Sprintf("%s[%d]", path, i), func(z any) { t[i] = z })
		}
	}
	return issues
}

// yamlToJSONValue decodes a YAML document into a JSON-compatible
// interface{} tree, the only types jsonschema.Schema.Validate accepts.
func yamlToJSONValue(raw []byte) (any, error) {
	var v any
	if err := yaml.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return toJSONTypes(v), nil
}

// toJSONTypes rewrites what yaml.v3 decodes beyond JSON: an unquoted
// timestamp becomes time.Time and a mapping with a non-string key
// map[any]any. JSON knows neither, so they become a string and a
// string-keyed map, as a JSON parser would read the same text.
func toJSONTypes(v any) any {
	switch t := v.(type) {
	case time.Time:
		if t.Equal(t.Truncate(24*time.Hour)) && t.Location() == time.UTC {
			return t.Format(time.DateOnly)
		}
		return t.Format(time.RFC3339Nano)
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			m[fmt.Sprint(k)] = toJSONTypes(val)
		}
		return m
	case map[string]any:
		for k, val := range t {
			t[k] = toJSONTypes(val)
		}
	case []any:
		for i, val := range t {
			t[i] = toJSONTypes(val)
		}
	}
	return v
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
