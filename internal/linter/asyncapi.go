package linter

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

// asyncAPISource holds what lint reads from an AsyncAPI 3 document: the
// keys of the root operations, with their action, and of the root
// channels. When notChecked is set, the references into the source are
// not resolved and notChecked says why.
type asyncAPISource struct {
	operations map[string]string
	channels   map[string]bool
	notChecked string
}

// asyncAPIIndex maps a source name to its AsyncAPI document. A source
// that failed to load is absent: its error was already reported.
type asyncAPIIndex map[string]*asyncAPISource

// loadAsyncAPISources reads the local asyncapi sources. Plain HTTP ones
// are refused like every other source; HTTPS ones are not fetched.
func loadAsyncAPISources(descs []model.SourceDescription, basePath string) (asyncAPIIndex, []Issue) {
	index := asyncAPIIndex{}
	var issues []Issue
	for _, src := range descs {
		if src.Type != "asyncapi" {
			continue
		}
		r := oasresolver.SourceResult{Name: src.Name}
		var source *asyncAPISource
		if u, err := url.Parse(src.URL); err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) {
			if strings.EqualFold(u.Scheme, "https") {
				index[src.Name] = &asyncAPISource{notChecked: "lint does not fetch remote AsyncAPI documents"}
				continue
			}
			r.Err = fmt.Errorf("%w\n\turl: %s", oasresolver.ErrPlainHTTP, u.Redacted())
		} else {
			r.URL = src.URL
			if r.Path, r.Err = oasresolver.ResolveURL(src.URL, basePath); r.Err == nil {
				source, r.Err = readAsyncAPIFile(r.Path)
			}
		}
		if r.Err != nil {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     "sourceDescriptions[" + src.Name + "]",
				Message:  sourceErrMessage(r),
			})
			continue
		}
		index[src.Name] = source
	}
	return index, issues
}

func readAsyncAPIFile(path string) (*asyncAPISource, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, errors.New("is a directory")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	top, err := parser.DecodeYAML(raw)
	if err != nil {
		return nil, err
	}
	if top == nil || top.Kind != yaml.MappingNode {
		return nil, errors.New("top-level YAML must be a mapping")
	}
	root := mappingValues(top)
	version := scalarValue(root["asyncapi"])
	if !strings.HasPrefix(version, "3.") {
		return &asyncAPISource{notChecked: fmt.Sprintf("lint resolves AsyncAPI 3.x documents only, this one declares asyncapi %q", version)}, nil
	}
	source := &asyncAPISource{operations: map[string]string{}, channels: map[string]bool{}}
	for id, op := range mappingValues(root["operations"]) {
		source.operations[id] = scalarValue(mappingValues(op)["action"])
	}
	for id := range mappingValues(root["channels"]) {
		source.channels[id] = true
	}
	return source, nil
}

// mappingValues returns the scalar-keyed entries of a mapping node, or
// nil for any other node.
func mappingValues(n *yaml.Node) map[string]*yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	out := make(map[string]*yaml.Node, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		if k := n.Content[i]; k.Kind == yaml.ScalarNode {
			out[k.Value] = n.Content[i+1]
		}
	}
	return out
}

func scalarValue(n *yaml.Node) string {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag == "!!null" {
		return ""
	}
	return n.Value
}

// asyncNotChecked is the warning for a reference into an asyncapi
// source lint cannot resolve.
func asyncNotChecked(path, target, sourceName, reason string) Issue {
	return Issue{
		Severity: SeverityWarning,
		Path:     path,
		Message:  fmt.Sprintf("%q not checked: %s (source %q)", target, reason, sourceName),
	}
}

// checkAsyncOperation checks that an operationId or operationPath into
// an asyncapi source names a root operation, and that the step's action
// matches the operation's. A source absent from the index failed to
// load (already reported) or was not loaded at all (no base path).
func checkAsyncOperation(step model.Step, path, opID, sourceName string, async asyncAPIIndex) []Issue {
	src, loaded := async[sourceName]
	if !loaded {
		return nil
	}
	if src.notChecked != "" {
		return []Issue{asyncNotChecked(path, opID, sourceName, src.notChecked)}
	}
	action, found := src.operations[opID]
	if !found {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operation %q not found in source %q", opID, sourceName),
		}}
	}
	if step.Action != "" && action != "" && step.Action != action {
		return []Issue{{
			Severity: SeverityWarning,
			Path:     path,
			Message: fmt.Sprintf(
				"step action %q differs from action %q of operation %q in source %q: possibly a perspective difference (the workflow may describe the client, the AsyncAPI document the server), see OAI/Arazzo-Specification#692",
				step.Action, action, opID, sourceName,
			),
		}}
	}
	return nil
}

// checkAsyncOperationPath checks an operationPath into an asyncapi
// source: its pointer must address a root operation, '/operations/<id>'.
func checkAsyncOperationPath(step model.Step, path, pointer, sourceName string, async asyncAPIIndex) []Issue {
	src, loaded := async[sourceName]
	if !loaded {
		return nil
	}
	if src.notChecked != "" {
		return []Issue{asyncNotChecked(path, pointer, sourceName, src.notChecked)}
	}
	opID, ok := oasresolver.AsyncOperationPointerTarget(pointer)
	if !ok {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message: fmt.Sprintf(
				"operationPath pointer %q does not address an AsyncAPI operation\n\thint: expected #/operations/<operationId>",
				pointer,
			),
		}}
	}
	return checkAsyncOperation(step, path, opID, sourceName, async)
}
