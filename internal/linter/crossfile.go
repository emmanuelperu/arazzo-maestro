// Cross-file validation pass, resolves the `sourceDescriptions[].url`
// references, loads each OpenAPI document from disk via the
// oasresolver package, and checks that every step's operation
// reference (`operationId` or `operationPath`) points at an operation
// that actually exists in the right source. Local AsyncAPI 3 sources
// are read too, for their root operations and channels.
//
// HTTPS URLs are fetched only when remote loading is explicitly allowed:
// by default lint stays offline and deterministic (eco-design rule).

package linter

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
)

// operationIndex maps a source name → its loaded OpenAPI source.
type operationIndex map[string]*oasresolver.Source

func lintCrossFile(ctx context.Context, doc *model.ArazzoDocument, basePath string, remote oasresolver.RemoteOptions) []Issue {
	if doc == nil {
		return nil
	}
	// Without a base path no source is loaded, but the references are
	// still checked for syntax and declared sources.
	var index operationIndex
	var async asyncAPIIndex
	var issues []Issue
	if basePath != "" {
		index, async, issues = buildOperationIndex(ctx, doc, basePath, remote)
	}
	implicitSource, multipleSources := shortOperationSource(doc.SourceDescriptions)
	// Declared type per source: operation references must land on an
	// openapi source, and LoadAll skips the other types without a
	// SourceResult, so absence from the index is only benign (already
	// reported as a loading error) for openapi sources.
	sourceTypes := make(map[string]string, len(doc.SourceDescriptions))
	for _, s := range doc.SourceDescriptions {
		sourceTypes[s.Name] = s.Type
	}
	for i := range doc.Workflows {
		wf := &doc.Workflows[i]
		for _, step := range wf.Steps {
			issues = append(issues, checkStepOperation(step, wf, index, async, implicitSource, multipleSources, sourceTypes)...)
			issues = append(issues, checkStepOperationPath(step, wf, index, async, sourceTypes)...)
			issues = append(issues, checkStepChannelPath(step, wf, async, sourceTypes)...)
		}
	}
	return issues
}

// shortOperationSource returns the source a short `operationId: foo`
// resolves to, or ambiguous when several compete. Per the spec only non
// arazzo sources compete; with none, every source does, so a short
// operationId still lands on a type error rather than passing.
func shortOperationSource(sources []model.SourceDescription) (name string, ambiguous bool) {
	var candidates []string
	for _, s := range sources {
		if s.Type != "arazzo" {
			candidates = append(candidates, s.Name)
		}
	}
	if len(candidates) == 0 {
		for _, s := range sources {
			candidates = append(candidates, s.Name)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], false
	}
	return "", len(candidates) > 1
}

// nonOpenAPISource returns the declared type when it prevents operation
// resolution (anything other than openapi, whose absence from the index
// means a loading error that was already reported).
func nonOpenAPISource(sourceTypes map[string]string, name string) (string, bool) {
	typ, declared := sourceTypes[name]
	if !declared || typ == "" || typ == "openapi" {
		return "", false
	}
	return typ, true
}

func buildOperationIndex(ctx context.Context, doc *model.ArazzoDocument, basePath string, remote oasresolver.RemoteOptions) (operationIndex, asyncAPIIndex, []Issue) {
	index := make(operationIndex, len(doc.SourceDescriptions))
	var issues []Issue
	for _, r := range oasresolver.LoadAll(ctx, doc.SourceDescriptions, basePath, remote) {
		if r.Err != nil {
			issues = append(issues, Issue{
				Severity: SeverityError,
				Path:     "sourceDescriptions[" + r.Name + "]",
				Message:  sourceErrMessage(r),
			})
			continue
		}
		index[r.Name] = r.Source
	}
	async, asyncIssues := loadAsyncAPISources(doc.SourceDescriptions, basePath)
	return index, async, append(issues, asyncIssues...)
}

func sourceErrMessage(r oasresolver.SourceResult) string {
	if errors.Is(r.Err, fs.ErrNotExist) {
		return fmt.Sprintf("file not found\n\turl: %s\n\tresolved to: %s", escapeControl(r.URL), escapeControl(r.Path))
	}
	errText := r.Err.Error()
	if r.Path == "" {
		return continuationLines(errText)
	}
	// The wrapped error repeats the path, which must not break a line.
	errText = strings.ReplaceAll(errText, r.Path, escapeControl(r.Path))
	if strings.Contains(errText, "\n") {
		// A loader error listing several problems starts on its own line,
		// like the ones after it.
		return "cannot load " + escapeControl(r.Path) + ":\n\t" + continuationLines(errText)
	}
	return "cannot load " + escapeControl(r.Path) + ": " + continuationLines(errText)
}

// continuationLines prints each line of a multi-line error as a
// tab-indented continuation of the finding, with its control characters
// escaped so no line of the error can pass for a finding of its own.
func continuationLines(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if i > 0 {
			line = strings.TrimPrefix(line, "\t")
		}
		lines[i] = escapeControl(line)
	}
	return strings.Join(lines, "\n\t")
}

// checkStepChannelPath validates a step's `channelPath`: the canonical
// '{$sourceDescriptions.<name>.url}#/channels/<channel>' form, naming
// a declared asyncapi source whose root channels hold the channel.
func checkStepChannelPath(step model.Step, wf *model.Workflow, async asyncAPIIndex, sourceTypes map[string]string) []Issue {
	if step.ChannelPath == "" {
		return nil
	}
	path := fmt.Sprintf("workflows[%s].steps[%s].channelPath", wf.WorkflowID, step.StepID)
	sourceName, channel, ok := oasresolver.ChannelPathTarget(step.ChannelPath)
	if !ok {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message: fmt.Sprintf(
				"malformed channelPath %q\n\thint: expected {$sourceDescriptions.<name>.url}#/channels/<channel>",
				step.ChannelPath,
			),
		}}
	}
	typ, declared := sourceTypes[sourceName]
	if !declared {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("channelPath references source description %q which does not exist", sourceName),
		}}
	}
	if typ != "asyncapi" {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("channelPath references source %q of type %q; channels live in an asyncapi source", sourceName, typeOrDefault(typ)),
		}}
	}
	src, loaded := async[sourceName]
	switch {
	case !loaded:
		return nil
	case src.notChecked != "":
		return []Issue{asyncNotChecked(path, "channel "+channel, sourceName, src.notChecked)}
	case !src.channels[channel]:
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("channel %q not found in source %q", channel, sourceName),
		}}
	}
	return nil
}

// typeOrDefault returns a source description type, an omitted one
// reading as openapi like everywhere else in the linter.
func typeOrDefault(typ string) string {
	if typ == "" {
		return "openapi"
	}
	return typ
}

// checkStepOperation validates a single step's `operationId` against
// the operation index. `implicitSource` is the source name a short-form
// (unqualified) operationId resolves to, empty when no single source
// can disambiguate (either zero or multiple declared).
func checkStepOperation(step model.Step, wf *model.Workflow, index operationIndex, async asyncAPIIndex, implicitSource string, multipleSources bool, sourceTypes map[string]string) []Issue {
	if step.OperationID == "" {
		return nil
	}
	path := fmt.Sprintf("workflows[%s].steps[%s].operationId", wf.WorkflowID, step.StepID)
	sourceName, opID, qualified := parseOperationRef(step.OperationID)
	if qualified && (sourceName == "" || opID == "") {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("malformed operationId %q: expected $sourceDescriptions.<name>.<operationId>", step.OperationID),
		}}
	}

	if !qualified {
		if multipleSources {
			return []Issue{{
				Severity: SeverityError,
				Path:     path,
				Message: fmt.Sprintf(
					"unqualified operationId %q but multiple sourceDescriptions are declared\n\thint: use $sourceDescriptions.<name>.%s to disambiguate",
					opID, escapeControl(opID),
				),
			}}
		}
		sourceName = implicitSource
	}
	if sourceName == "" {
		// No source declared at all, the JSON Schema pass already
		// reported sourceDescriptions as missing/empty.
		return nil
	}
	if _, declared := sourceTypes[sourceName]; !declared {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operationId references source description %q which does not exist", sourceName),
		}}
	}
	if typ, isOther := nonOpenAPISource(sourceTypes, sourceName); isOther {
		if typ == "asyncapi" {
			return checkAsyncOperation(step, path, opID, sourceName, async)
		}
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operationId references source %q of type %q; operations can only be resolved against an openapi or asyncapi source", sourceName, typ),
		}}
	}
	src, ok := index[sourceName]
	if !ok {
		// The source is declared but couldn't be loaded, the
		// source-loading error was already reported by
		// buildOperationIndex; don't pile on with a confusing
		// secondary message.
		return nil
	}
	if !src.HasOperationID(opID) {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operation %q not found in source %q", opID, sourceName),
		}}
	}
	return nil
}

// checkStepOperationPath validates a step's `operationPath`: the value
// must be the canonical '{$sourceDescriptions.<name>.url}#<pointer>'
// form, name a declared source, and its JSON pointer must address an
// operation that exists in that source.
func checkStepOperationPath(step model.Step, wf *model.Workflow, index operationIndex, async asyncAPIIndex, sourceTypes map[string]string) []Issue {
	if step.OperationPath == "" {
		return nil
	}
	path := fmt.Sprintf("workflows[%s].steps[%s].operationPath", wf.WorkflowID, step.StepID)
	sourceName, pointer, ok := oasresolver.SplitOperationPath(step.OperationPath)
	if !ok {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message: fmt.Sprintf(
				"malformed operationPath %q\n\thint: expected {$sourceDescriptions.<name>.url}#/paths/<escaped-path>/<method>",
				step.OperationPath,
			),
		}}
	}
	if _, declared := sourceTypes[sourceName]; !declared {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operationPath references source description %q which does not exist", sourceName),
		}}
	}
	if typ, isOther := nonOpenAPISource(sourceTypes, sourceName); isOther {
		if typ == "asyncapi" {
			return checkAsyncOperationPath(step, path, pointer, sourceName, async)
		}
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("operationPath references source %q of type %q; operations can only be resolved against an openapi or asyncapi source", sourceName, typ),
		}}
	}
	src, loaded := index[sourceName]
	if !loaded {
		// The source is declared but couldn't be loaded; the loading
		// error was already reported by buildOperationIndex.
		return nil
	}
	method, opPath, isOp := oasresolver.OperationPointerTarget(pointer)
	if !isOp {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message: fmt.Sprintf(
				"operationPath pointer %q does not address an operation\n\thint: expected #/paths/<escaped-path>/<method>",
				pointer,
			),
		}}
	}
	if _, err := src.ResolveOperationPointer(pointer); err != nil {
		return []Issue{{
			Severity: SeverityError,
			Path:     path,
			Message:  fmt.Sprintf("no %s operation on path %q in source %q", method, opPath, sourceName),
		}}
	}
	return nil
}

// parseOperationRef recognises the two accepted forms of operationId:
//
//	"createOrder"                            → short form (qualified=false)
//	"$sourceDescriptions.shop-api.createOrder" → qualified form
func parseOperationRef(ref string) (source, opID string, qualified bool) {
	const prefix = "$sourceDescriptions."
	if !strings.HasPrefix(ref, prefix) {
		return "", ref, false
	}
	rest := strings.TrimPrefix(ref, prefix)
	idx := strings.Index(rest, ".")
	if idx < 0 {
		return rest, "", true
	}
	return rest[:idx], rest[idx+1:], true
}
