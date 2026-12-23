package main

import (
	"fmt"
	"strings"
	"testing"
)

// writeRepeatedTextDoc writes a valid 1 MiB document whose single 1 MiB
// string is aliased 80 times in an input default and 80 times in a payload.
func writeRepeatedTextDoc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeArazzo(t, dir, "api.yaml", `openapi: 3.0.3
info: {title: t, version: '1'}
servers: [{url: http://localhost:8080}]
paths:
  /items:
    post:
      operationId: createItem
      requestBody:
        content:
          application/json:
            schema: {type: array, items: {type: string}}
      responses:
        '200': {description: OK}
`)
	aliases := "[" + strings.TrimSuffix(strings.Repeat("*blob, ", 80), ", ") + "]"
	return writeArazzo(t, dir, "big.arazzo.yaml", `arazzo: 1.0.1
info: {title: t, version: '1'}
x-blob: &blob `+strings.Repeat("a", 1<<20)+`
sourceDescriptions: [{name: api, url: ./api.yaml, type: openapi}]
workflows:
  - workflowId: big
    inputs:
      type: object
      properties:
        items:
          type: array
          default: `+aliases+`
    steps:
      - stepId: create
        operationId: createItem
        requestBody:
          contentType: application/json
          payload: `+aliases+`
        successCriteria:
          - condition: $statusCode == 200
`)
}

func TestCommandsRefuseTextRepeatedByAliases(t *testing.T) {
	src := writeRepeatedTextDoc(t)
	for _, tt := range []struct {
		name   string
		args   []string
		writes bool
	}{
		{"lint", []string{"lint", src}, false},
		{"view html", []string{"view", src, "--format", "html"}, true},
		{"view mermaid", []string{"view", src, "--format", "mermaid"}, true},
		{"view markdown", []string{"view", src, "--format", "markdown"}, true},
		{"view mcp", []string{"view", src, "--format", "mcp"}, true},
		{"test gen e2e", []string{"test", "gen", "e2e", src}, true},
		{"test gen perf", []string{"test", "gen", "perf", src}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := t.TempDir()
			args := tt.args
			if tt.writes {
				args = append(args, "--output", out)
			}
			stdout, stderr, err := runCmd(t, args...)
			printed := stdout + stderr
			if err == nil {
				t.Error("err = nil, want the command to fail")
			} else {
				printed += err.Error()
			}
			if !strings.Contains(printed, "aliases") || !strings.Contains(printed, "8388608") {
				t.Errorf("output does not mention aliases and 8388608:\n%.300s", printed)
			}
			assertNoFileWritten(t, out)
		})
	}
}

// The merged key is not allowed in a step, so the schema pass would quote
// the 1 MiB key once per step.
func TestCommandsDoNotPrintRepeatedTextOnSchemaErrors(t *testing.T) {
	var doc strings.Builder
	doc.WriteString("arazzo: 1.0.1\ninfo: {title: t, version: '1'}\nsourceDescriptions: [{name: api, url: ./api.yaml, type: openapi}]\nx-blob: &blob\n  ? " +
		strings.Repeat("a", 1<<20) + "\n  : v\nworkflows:\n  - workflowId: big\n    steps:\n")
	for i := range 80 {
		fmt.Fprintf(&doc, "      - {<<: *blob, stepId: s%d, operationId: createItem}\n", i)
	}
	src := writeArazzo(t, t.TempDir(), "merged.arazzo.yaml", doc.String())
	out := t.TempDir()
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"lint", []string{"lint", src}},
		{"test gen e2e", []string{"test", "gen", "e2e", src, "--output", out}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, err := runCmd(t, tt.args...)
			if err == nil {
				t.Fatal("err = nil, want the command to fail")
			}
			printed := stdout + stderr + err.Error()
			if len(printed) > 1024 {
				t.Errorf("printed %d bytes, want at most 1024", len(printed))
			}
			if !strings.Contains(printed, "aliases") || !strings.Contains(printed, "8388608") {
				t.Errorf("output does not mention aliases and 8388608:\n%.300s", printed)
			}
			assertNoFileWritten(t, out)
		})
	}
}
