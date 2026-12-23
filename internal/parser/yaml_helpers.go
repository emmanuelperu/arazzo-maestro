package parser

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"

	"gopkg.in/yaml.v3"
)

type kv struct {
	Key   string
	Value *yaml.Node
}

func mappingPairs(n *yaml.Node) []kv {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	pairs := make([]kv, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		pairs = append(pairs, kv{
			Key:   n.Content[i].Value,
			Value: n.Content[i+1],
		})
	}
	return pairs
}

// scalarString returns "" for nil, non-scalar and explicit null nodes.
func scalarString(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode {
		return ""
	}
	if n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

func nodeToAny(n *yaml.Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil
		}
		return nodeToAny(n.Content[0])
	case yaml.ScalarNode:
		return scalarToAny(n)
	case yaml.SequenceNode:
		items := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			items = append(items, nodeToAny(c))
		}
		return items
	case yaml.MappingNode:
		m := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			m[n.Content[i].Value] = nodeToAny(n.Content[i+1])
		}
		return m
	case yaml.AliasNode:
		return nodeToAny(n.Alias)
	}
	return nil
}

func scalarToAny(n *yaml.Node) any {
	switch n.Tag {
	case "!!null":
		return nil
	case "!!bool":
		var b bool
		if err := n.Decode(&b); err == nil {
			return b
		}
		return n.Value
	case "!!int":
		if v, ok := leadingZeroDecimal(n.Value); ok {
			return v
		}
		var v int64
		if err := n.Decode(&v); err == nil {
			return v
		}
		return n.Value
	case "!!float":
		if v, err := strconv.ParseFloat(n.Value, 64); err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) {
			return v
		}
		return n.Value
	}
	return n.Value
}

// maxExpandedNodes bounds the nodes a document may expand to once aliases
// are followed, which stops "billion laughs" alias bombs.
const maxExpandedNodes = 1_000_000

// maxAliasedBytes bounds the text a document may repeat through aliases:
// a few nodes can repeat one long string into gigabytes of output.
const maxAliasedBytes = 8 << 20

// maxNestingDepth bounds how deep collections nest once aliases are
// followed, the node under the document being depth 1: rendered output grows with
// depth times size.
const maxNestingDepth = 128

// ErrExpansionLimit is wrapped by the error of a document past
// maxExpandedNodes, maxAliasedBytes or maxNestingDepth.
var ErrExpansionLimit = errors.New("YAML expansion limit exceeded")

// checkAliases rejects alias cycles, alias bombs (too many nodes or too
// much repeated text) and nesting deeper than maxNestingDepth before the
// tree is walked (root is the document node): yaml.v3 guards cycles and
// node counts when decoding into Go values, not into a yaml.Node.
func checkAliases(root *yaml.Node) error {
	expanded, aliasedBytes := 0, 0
	active := map[*yaml.Node]bool{}
	var walk func(n *yaml.Node, depth int, aliased bool) error
	walk = func(n *yaml.Node, depth int, aliased bool) error {
		if n == nil {
			return nil
		}
		if depth > maxNestingDepth {
			return &ArazzoParseError{Msg: fmt.Sprintf("invalid YAML: line %d: nesting depth exceeds %d", n.Line, maxNestingDepth), Err: ErrExpansionLimit}
		}
		if active[n] {
			return errf("invalid YAML: line %d: alias refers to the node that contains it", n.Line)
		}
		if expanded++; expanded > maxExpandedNodes {
			return &ArazzoParseError{Msg: fmt.Sprintf("invalid YAML: aliases expand to more than %d nodes", maxExpandedNodes), Err: ErrExpansionLimit}
		}
		active[n] = true
		defer delete(active, n)
		if n.Kind == yaml.AliasNode {
			return walk(n.Alias, depth, true)
		}
		if aliased {
			if aliasedBytes += len(n.Value); aliasedBytes > maxAliasedBytes {
				return &ArazzoParseError{Msg: fmt.Sprintf("invalid YAML: aliases repeat more than %d bytes of text", maxAliasedBytes), Err: ErrExpansionLimit}
			}
		}
		for _, c := range n.Content {
			if err := walk(c, depth+1, aliased); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(root, 0, false)
}

// expandAliases replaces every alias with the node it names and applies
// YAML `<<` merge keys in place, so the walkers only meet mapping,
// sequence and scalar nodes. checkAliases must run first: it rules out
// alias cycles and bounds the expansion.
func expandAliases(n *yaml.Node, done map[*yaml.Node]bool) {
	if done[n] {
		return
	}
	done[n] = true
	for i, c := range n.Content {
		for c.Kind == yaml.AliasNode {
			c = c.Alias
		}
		n.Content[i] = c
		expandAliases(c, done)
	}
	if n.Kind == yaml.MappingNode {
		applyMergeKeys(n)
	}
}

// applyMergeKeys inlines the pairs of `<<` merge keys where they appear.
// Per the YAML merge key spec, explicit keys win over merged ones and,
// within a sequence of merged maps, earlier maps win over later ones.
func applyMergeKeys(n *yaml.Node) {
	seen := map[string]bool{}
	hasMerge := false
	for i := 0; i+1 < len(n.Content); i += 2 {
		if isMergeKey(n.Content[i]) {
			hasMerge = true
		} else {
			seen[n.Content[i].Value] = true
		}
	}
	if !hasMerge {
		return
	}
	content := make([]*yaml.Node, 0, len(n.Content))
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if !isMergeKey(k) {
			content = append(content, k, v)
			continue
		}
		sources := []*yaml.Node{v}
		if v.Kind == yaml.SequenceNode {
			sources = v.Content
		}
		for _, src := range sources {
			for j := 0; src.Kind == yaml.MappingNode && j+1 < len(src.Content); j += 2 {
				if key := src.Content[j].Value; !seen[key] {
					seen[key] = true
					content = append(content, src.Content[j], src.Content[j+1])
				}
			}
		}
	}
	n.Content = content
}

func isMergeKey(k *yaml.Node) bool {
	return k.Kind == yaml.ScalarNode && k.Tag == "!!merge"
}

var leadingZeroRe = regexp.MustCompile(`^[-+]?0[0-9]+$`)

// leadingZeroDecimal reads 0NNN as decimal, as YAML 1.2 does; yaml.v3
// keeps the YAML 1.1 octal reading.
func leadingZeroDecimal(s string) (int64, bool) {
	if !leadingZeroRe.MatchString(s) {
		return 0, false
	}
	v, err := strconv.ParseInt(s, 10, 64)
	return v, err == nil
}
