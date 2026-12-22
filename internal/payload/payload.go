// Package payload applies Arazzo Payload Replacement Objects to a request
// body payload. A replacement sets the value at a JSON-pointer target
// (RFC 6901) before the body is serialised, so the generated test carries
// the injected value rather than dropping it silently.
package payload

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/expr"
	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

// Apply returns a copy of root with each replacement's value set at its
// JSON-pointer target. The input is never mutated (the model payload is
// shared with the renderer and the other generator). Targets that do not
// resolve against the payload are returned, in order, so the caller can
// surface them instead of failing silently. Replacements whose target
// is not a JSON pointer (see PointerTarget) are skipped, not reported.
func Apply(root any, repls []model.Replacement) (any, []string) {
	if !slices.ContainsFunc(repls, PointerTarget) {
		return root, nil
	}
	text, isText := root.(string)
	var parsed any
	if isText && decodeJSONText(text, &parsed) {
		root = parsed
	} else {
		isText = false
	}
	out := deepCopy(root)
	var unresolved []string
	for _, r := range repls {
		if !PointerTarget(r) {
			continue
		}
		next, ok := setAtPointer(out, r.Target, deepCopy(r.Value))
		if !ok {
			unresolved = append(unresolved, r.Target)
			continue
		}
		out = next
	}
	if isText {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return text, targets(repls)
		}
		return strings.TrimSuffix(buf.String(), "\n"), unresolved
	}
	return out, unresolved
}

// ApplyDecoded is Apply, except that a JSON text payload a JSON-pointer
// replacement targets is returned decoded, so the values it injects
// (runtime expressions included) are serialised as in a structured
// payload, whatever the spacing of the original text.
func ApplyDecoded(root any, repls []model.Replacement) (any, []string) {
	out, unresolved := Apply(root, repls)
	_, isText := root.(string)
	text, ok := out.(string)
	var parsed any
	if isText && ok && slices.ContainsFunc(repls, PointerTarget) && decodeJSONText(text, &parsed) {
		return parsed, unresolved
	}
	return out, unresolved
}

// PointerTarget reports whether the replacement's target is a JSON
// pointer: an explicit jsonpointer selector type, or none (the default
// for a JSON body). JSONPath and XPath targets are not evaluated.
func PointerTarget(r model.Replacement) bool {
	return r.TargetSelectorType == "" || r.TargetSelectorType == "jsonpointer"
}

// decodeJSONText parses a payload written as a JSON object or array in a
// string (the form the Arazzo specification's own requestBody example
// uses); numbers stay json.Number so re-encoding keeps their exact text.
func decodeJSONText(text string, out *any) bool {
	if !json.Valid([]byte(text)) {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		return false
	}
	switch (*out).(type) {
	case map[string]any, []any:
		return true
	}
	return false
}

func targets(repls []model.Replacement) []string {
	out := make([]string, len(repls))
	for i, r := range repls {
		out[i] = r.Target
	}
	return out
}

// setAtPointer sets value at the RFC 6901 pointer and returns the
// (possibly new) root. An empty pointer replaces the whole document. It
// reports ok=false when an intermediate token does not address an
// existing container.
func setAtPointer(root any, pointer string, value any) (any, bool) {
	if pointer == "" {
		return value, true
	}
	if !strings.HasPrefix(pointer, "/") {
		return root, false
	}
	tokens := strings.Split(pointer[1:], "/")
	for i := range tokens {
		if !validEscapes(tokens[i]) {
			return root, false
		}
		tokens[i] = expr.UnescapeJSONPointer(tokens[i])
	}
	return setTokens(root, tokens, value)
}

// validEscapes reports whether every '~' in a reference token starts one
// of the two escapes RFC 6901 section 3 defines, '~0' and '~1'.
func validEscapes(token string) bool {
	for i := 0; i < len(token); i++ {
		if token[i] == '~' && (i+1 == len(token) || (token[i+1] != '0' && token[i+1] != '1')) {
			return false
		}
	}
	return true
}

func setTokens(node any, tokens []string, value any) (any, bool) {
	token := tokens[0]
	last := len(tokens) == 1
	switch n := node.(type) {
	case map[string]any:
		if last {
			n[token] = value
			return n, true
		}
		child, ok := n[token]
		if !ok {
			return node, false
		}
		newChild, ok := setTokens(child, tokens[1:], value)
		if !ok {
			return node, false
		}
		n[token] = newChild
		return n, true
	case []any:
		// '-' names the element after the last one (RFC 6901 section 4);
		// setting it appends, as JSON Patch 'add' does.
		if token == "-" && last {
			return append(n, value), true
		}
		idx, err := strconv.Atoi(token)
		// RFC 6901 array indices are canonical decimals: reject a leading
		// '+' or leading zeros (Atoi accepts both) so "/items/01" does not
		// silently address index 1.
		if err != nil || idx < 0 || idx >= len(n) || token != strconv.Itoa(idx) {
			return node, false
		}
		if last {
			n[idx] = value
			return n, true
		}
		newChild, ok := setTokens(n[idx], tokens[1:], value)
		if !ok {
			return node, false
		}
		n[idx] = newChild
		return n, true
	default:
		return node, false
	}
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = deepCopy(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = deepCopy(val)
		}
		return out
	default:
		return v
	}
}
