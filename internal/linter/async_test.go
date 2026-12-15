package linter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

// asyncDoc mirrors the Arazzo 1.1 spec's async step example (Step Object
// Examples): an HTTP call, a send and a receive joined by dependsOn.
const asyncDoc = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: events
    url: ./events.asyncapi.yaml
    type: asyncapi
workflows:
  - workflowId: wf
    inputs:
      type: object
      properties:
        correlationId: { type: string }
    steps:
      - stepId: ping
        operationId: $sourceDescriptions.api.ping
        successCriteria:
          - condition: $statusCode == 200
      - stepId: placeOrder
        operationId: $sourceDescriptions.events.placeOrder
        action: send
        requestBody:
          payload:
            productId: 42
      - stepId: confirmOrder
        channelPath: '{$sourceDescriptions.events.url}#/channels/orderConfirmed'
        action: receive
        correlationId: $inputs.correlationId
        timeout: 6000
        dependsOn:
          - placeOrder
        outputs:
          orderId: $message.payload#/orderId
`

// eventsAsyncAPI defines every operation and channel asyncDoc references,
// with the actions its steps declare.
const eventsAsyncAPI = `
asyncapi: 3.0.0
info: { title: Events, version: 1.0.0 }
channels:
  orderPlaced:
    address: orders.placed
  orderConfirmed:
    address: orders.confirmed
operations:
  placeOrder:
    action: send
    channel: { $ref: '#/channels/orderPlaced' }
  confirmOrder:
    action: receive
    channel: { $ref: '#/channels/orderConfirmed' }
`

func writeAsyncProject(t *testing.T, src string, withAsyncFile bool) string {
	t.Helper()
	if !withAsyncFile {
		path, _ := setupArazzoProject(t, src, tinyOpenAPI)
		return path
	}
	return writeAsyncProjectWith(t, src, eventsAsyncAPI)
}

// writeAsyncProjectWith writes the Arazzo document, tinyOpenAPI and the
// given AsyncAPI document as events.asyncapi.yaml in a fresh directory.
func writeAsyncProjectWith(t *testing.T, src, asyncapi string) string {
	t.Helper()
	path, dir := setupArazzoProject(t, src, tinyOpenAPI)
	if err := os.WriteFile(filepath.Join(dir, "events.asyncapi.yaml"), []byte(asyncapi), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLintAcceptsSpecAsyncSteps(t *testing.T) {
	issues, err := LintFile(t.Context(), writeAsyncProject(t, asyncDoc, true), oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	// The send's operationId and the receive's channelPath both resolve
	// against the AsyncAPI 3.0 document, with matching actions.
	for _, issue := range issues {
		t.Errorf("unexpected finding: %s", issue)
	}
}

func TestLintReportsMissingAsyncAPIFile(t *testing.T) {
	issues, err := LintFile(t.Context(), writeAsyncProject(t, asyncDoc, false), oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	if !containsMessage(issues, "file not found") {
		t.Errorf("expected a missing asyncapi file error, got %v", issues)
	}
}

func TestSchemaRejectsUnknownAction(t *testing.T) {
	doc := strings.Replace(asyncDoc, "action: send", "action: publish", 1)
	if issues := lintSchema([]byte(doc)); !containsMessage(issues, "value must be") {
		t.Errorf("expected an enum issue on action, got %v", issues)
	}
}

func TestCrossFileChecksChannelPath(t *testing.T) {
	tests := []struct {
		name, channelPath, want string
	}{
		{"not the spec form", "$sourceDescriptions.events#/channels/x", "malformed channelPath"},
		{"pointer outside channels", "{$sourceDescriptions.events.url}#/operations/x", "malformed channelPath"},
		{"empty channel", "{$sourceDescriptions.events.url}#/channels/", "malformed channelPath"},
		{"unknown source", "{$sourceDescriptions.nope.url}#/channels/x", `source description "nope" which does not exist`},
		{"openapi source", "{$sourceDescriptions.api.url}#/channels/x", `source "api" of type "openapi"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Replace(asyncDoc, "'{$sourceDescriptions.events.url}#/channels/orderConfirmed'", "'"+tt.channelPath+"'", 1)
			issues, err := LintFile(t.Context(), writeAsyncProject(t, src, true), oasresolver.DefaultRemoteOptions())
			if err != nil {
				t.Fatal(err)
			}
			if !containsMessage(issues, tt.want) {
				t.Errorf("expected an issue containing %q, got %v", tt.want, issues)
			}
		})
	}
}

func TestSemanticChecksStepDependsOn(t *testing.T) {
	tests := []struct {
		name, dep, want string
	}{
		{"current workflow step", "placeOrder", ""},
		{"other workflow step", "$workflows.other.steps.prepare", ""},
		{"other document step", "$sourceDescriptions.flows.wf.steps.x", ""},
		{"step of a non-arazzo source", "$sourceDescriptions.events.wf.steps.x", `source description "events" is of type "asyncapi"`},
		{"itself", "confirmOrder", "cannot depend on itself"},
		{"itself, qualified", "$workflows.wf.steps.confirmOrder", `step "confirmOrder" cannot depend on itself`},
		{"current workflow step, qualified", "$workflows.wf.steps.placeOrder", `use the stepId "placeOrder" directly`},
		{"unknown step", "nope", `step "nope" does not exist in this workflow`},
		{"unknown workflow", "$workflows.nope.steps.prepare", `workflow "nope" does not exist`},
		{"unknown step in other workflow", "$workflows.other.steps.nope", `step "nope" does not exist in workflow "other"`},
		{"unknown source", "$sourceDescriptions.nope.wf.steps.x", `source description "nope" does not exist`},
		{"malformed workflows form", "$workflows.other", "malformed dependsOn"},
		{"other expression", "$inputs.x", "malformed dependsOn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := strings.Replace(asyncDoc, "          - placeOrder", "          - '"+tt.dep+"'", 1)
			src = strings.Replace(src, "sourceDescriptions:\n", "sourceDescriptions:\n  - { name: flows, url: ./flows.arazzo.yaml, type: arazzo }\n", 1) +
				"  - workflowId: other\n    steps:\n      - stepId: prepare\n        operationId: $sourceDescriptions.api.ping\n"
			doc, err := parser.ParseBytes([]byte(src))
			if err != nil {
				t.Fatal(err)
			}
			issues := lintSemantic(doc)
			if tt.want == "" {
				for _, issue := range issues {
					t.Errorf("unexpected issue: %s", issue)
				}
				return
			}
			if !containsMessage(issues, tt.want) {
				t.Errorf("expected an issue containing %q, got %v", tt.want, issues)
			}
		})
	}
}

func TestSemanticWarnsOnMisplacedAsyncFields(t *testing.T) {
	tests := []struct {
		name, from, to, want string
	}{
		{"action on an openapi step", "operationId: $sourceDescriptions.api.ping", "operationId: $sourceDescriptions.api.ping\n        action: send", "action only applies to steps on an asyncapi source, not an openapi source"},
		{"correlationId on a send step", "action: send", "action: send\n        correlationId: $inputs.correlationId", "correlationId only applies to steps with action: receive"},
		{"correlationId referencing a later step", "correlationId: $inputs.correlationId", "correlationId: $steps.later.outputs.id", `"later"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := parser.ParseBytes([]byte(strings.Replace(asyncDoc, tt.from, tt.to, 1)))
			if err != nil {
				t.Fatal(err)
			}
			if issues := lintSemantic(doc); !containsMessage(issues, tt.want) {
				t.Errorf("expected an issue containing %q, got %v", tt.want, issues)
			}
		})
	}
}
