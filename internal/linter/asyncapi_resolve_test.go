package linter

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelperu/arazzo-maestro/internal/oasresolver"
	"github.com/emmanuelperu/arazzo-maestro/internal/parser"
)

const (
	placeOrderRef     = "operationId: $sourceDescriptions.events.placeOrder"
	confirmChannelRef = "channelPath: '{$sourceDescriptions.events.url}#/channels/orderConfirmed'"
	placeOrderPath    = "workflows[wf].steps[placeOrder]"
	confirmOrderPath  = "workflows[wf].steps[confirmOrder]"
)

// hostileAsyncAPI adds keys a JSON Pointer must escape, a non-ASCII one
// and a path-like one to eventsAsyncAPI.
const hostileAsyncAPI = eventsAsyncAPI + `  orders/v1~beta:
    action: send
    channel: { $ref: '#/channels/orderPlaced' }
  créerCommande:
    action: send
    channel: { $ref: '#/channels/orderPlaced' }
x-more-channels: {}
`

// singleAsyncSourceDoc declares the asyncapi source alone, so a short
// operationId resolves against it.
const singleAsyncSourceDoc = `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: events
    url: ./events.asyncapi.yaml
    type: asyncapi
workflows:
  - workflowId: wf
    steps:
      - stepId: placeOrder
        operationId: placeOrder
        action: send
`

func lintAsync(t *testing.T, arazzo, asyncapi string) []Issue {
	t.Helper()
	issues, err := LintFile(t.Context(), writeAsyncProjectWith(t, arazzo, asyncapi), oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	return issues
}

func replaceOnce(t *testing.T, src, old, replacement string) string {
	t.Helper()
	if strings.Count(src, old) != 1 {
		t.Fatalf("fixture no longer contains %q exactly once", old)
	}
	return strings.Replace(src, old, replacement, 1)
}

// assertResolvedFinding checks the outcome of one resolved reference:
// with want empty, lint reports nothing at all; otherwise it reports an
// error at path whose message holds every part of want, and no
// "not checked" warning.
func assertResolvedFinding(t *testing.T, issues []Issue, path string, want []string) {
	t.Helper()
	if containsMessage(issues, "not checked") {
		t.Errorf("a local AsyncAPI 3.x reference must be resolved, not skipped, got %v", issues)
	}
	if len(want) == 0 {
		for _, issue := range issues {
			t.Errorf("unexpected finding: %s", issue)
		}
		return
	}
	for _, issue := range issues {
		if issue.Severity != SeverityError || issue.Path != path {
			continue
		}
		matches := true
		for _, part := range want {
			matches = matches && strings.Contains(issue.Message, part)
		}
		if matches {
			return
		}
	}
	t.Errorf("want an error at %s containing %q, got %v", path, want, issues)
}

func TestLintResolvesAsyncAPIOperationID(t *testing.T) {
	tests := []struct {
		name, arazzo, asyncapi, old, replacement, path string
		want                                           []string
	}{
		{"qualified, present", asyncDoc, eventsAsyncAPI, "", "", "", nil},
		{"qualified, absent", asyncDoc, eventsAsyncAPI, placeOrderRef, "operationId: $sourceDescriptions.events.cancelOrder",
			placeOrderPath + ".operationId", []string{`"cancelOrder"`, "not found", `"events"`}},
		{"qualified, case differs", asyncDoc, eventsAsyncAPI, placeOrderRef, "operationId: $sourceDescriptions.events.PlaceOrder",
			placeOrderPath + ".operationId", []string{`"PlaceOrder"`, "not found"}},
		{"qualified, channel id instead of operation id", asyncDoc, eventsAsyncAPI, placeOrderRef, "operationId: $sourceDescriptions.events.orderPlaced",
			placeOrderPath + ".operationId", []string{`"orderPlaced"`, "not found"}},
		{"short form, single source, present", singleAsyncSourceDoc, eventsAsyncAPI, "", "", "", nil},
		{"short form, single source, absent", singleAsyncSourceDoc, eventsAsyncAPI, "operationId: placeOrder", "operationId: cancelOrder",
			placeOrderPath + ".operationId", []string{`"cancelOrder"`, "not found"}},
		{"non-ASCII id, present", asyncDoc, hostileAsyncAPI, placeOrderRef, "operationId: $sourceDescriptions.events.créerCommande", "", nil},
		{"id with slash and tilde, present", asyncDoc, hostileAsyncAPI, placeOrderRef, "operationId: '$sourceDescriptions.events.orders/v1~beta'", "", nil},
		{"id that is a root key, not an operation", asyncDoc, hostileAsyncAPI, placeOrderRef, "operationId: $sourceDescriptions.events.x-more-channels",
			placeOrderPath + ".operationId", []string{"not found"}},
		{"id with dot-dot and slash, absent", asyncDoc, eventsAsyncAPI, placeOrderRef, "operationId: '$sourceDescriptions.events.../../etc/passwd'",
			placeOrderPath + ".operationId", []string{"not found"}},
		{"id with a newline, absent", asyncDoc, eventsAsyncAPI, placeOrderRef, `operationId: "$sourceDescriptions.events.x\n[error] forged: line"`,
			placeOrderPath + ".operationId", []string{"not found"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := tt.arazzo
			if tt.old != "" {
				src = replaceOnce(t, src, tt.old, tt.replacement)
			}
			issues := lintAsync(t, src, tt.asyncapi)
			assertResolvedFinding(t, issues, tt.path, tt.want)
			for _, issue := range issues {
				if strings.Contains(issue.String(), "\n[error] forged") {
					t.Errorf("a document value forged a finding line: %q", issue.String())
				}
			}
		})
	}
}

func TestLintResolvesAsyncAPIOperationPath(t *testing.T) {
	path := placeOrderPath + ".operationPath"
	tests := []struct {
		name, asyncapi, pointer string
		want                    []string
	}{
		{"present", eventsAsyncAPI, "/operations/placeOrder", nil},
		{"absent", eventsAsyncAPI, "/operations/cancelOrder", []string{"cancelOrder"}},
		{"case differs", eventsAsyncAPI, "/operations/PlaceOrder", []string{"PlaceOrder"}},
		{"escaped slash and tilde, present", hostileAsyncAPI, "/operations/orders~1v1~0beta", nil},
		{"unescaped slash", hostileAsyncAPI, "/operations/orders/v1~0beta", []string{"/operations/orders/v1~0beta"}},
		{"percent-encoded non-ASCII, present", hostileAsyncAPI, "/operations/cr%C3%A9erCommande", nil},
		{"field inside an operation", eventsAsyncAPI, "/operations/placeOrder/action", []string{"/operations/placeOrder/action"}},
		{"operations object itself", eventsAsyncAPI, "/operations", []string{"/operations"}},
		{"channel instead of operation", eventsAsyncAPI, "/channels/orderPlaced", []string{"/channels/orderPlaced"}},
		{"openapi-style pointer", eventsAsyncAPI, "/paths/~1orders/post", []string{"/paths/~1orders/post"}},
		{"components operation", eventsAsyncAPI, "/components/operations/placeOrder", []string{"/components/operations/placeOrder"}},
		{"dot-dot segments", eventsAsyncAPI, "/operations/../channels/orderPlaced", []string{"/operations/../channels/orderPlaced"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// The published 1.1 schema refuses action next to operationPath
			// (OAI#657, see docs/SPEC_COMPLIANCE.md), so the step drops it.
			src := replaceOnce(t, asyncDoc, placeOrderRef+"\n        action: send", "operationPath: '{$sourceDescriptions.events.url}#"+tt.pointer+"'")
			assertResolvedFinding(t, lintAsync(t, src, tt.asyncapi), path, tt.want)
		})
	}
}

func TestLintResolvesAsyncAPIChannelPath(t *testing.T) {
	path := confirmOrderPath + ".channelPath"
	tests := []struct {
		name, asyncapi, channel string
		want                    []string
	}{
		{"present", eventsAsyncAPI, "orderConfirmed", nil},
		{"absent", eventsAsyncAPI, "orderShipped", []string{"orderShipped"}},
		{"case differs", eventsAsyncAPI, "OrderConfirmed", []string{"OrderConfirmed"}},
		{"operation id instead of channel", eventsAsyncAPI, "confirmOrder", []string{"confirmOrder"}},
		{"escaped slash and tilde, absent", eventsAsyncAPI, "..~1secrets~0x", []string{"../secrets~x"}},
		{"escaped slash, present", strings.Replace(eventsAsyncAPI, "channels:\n", "channels:\n  'a/b':\n    address: a.b\n", 1), "a~1b", nil},
		{"non-ASCII, present", strings.Replace(eventsAsyncAPI, "  orderConfirmed:\n", "  orderConfirmed:\n    address: orders.confirmed\n  commandeConfirmée:\n", 1), "commandeConfirm%C3%A9e", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := replaceOnce(t, asyncDoc, confirmChannelRef, "channelPath: '{$sourceDescriptions.events.url}#/channels/"+tt.channel+"'")
			assertResolvedFinding(t, lintAsync(t, src, tt.asyncapi), path, tt.want)
		})
	}
}

// notCheckedWarnings returns the warnings lint emits for references it
// accepts without resolving them.
func notCheckedWarnings(issues []Issue) []Issue {
	var warnings []Issue
	for _, issue := range issues {
		if issue.Severity == SeverityWarning && strings.Contains(issue.Message, "not checked") {
			warnings = append(warnings, issue)
		}
	}
	return warnings
}

func TestLintKeepsNotCheckedWarningForAsyncAPI2Documents(t *testing.T) {
	asyncapi2 := `
asyncapi: 2.6.0
info: { title: Events, version: 1.0.0 }
channels:
  orderConfirmed:
    subscribe:
      operationId: confirmOrder
      message: { payload: { type: object } }
`
	issues := lintAsync(t, asyncDoc, asyncapi2)
	for _, issue := range issues {
		if issue.Severity == SeverityError {
			t.Errorf("an AsyncAPI 2.x document must degrade to warnings, got error %s", issue)
		}
	}
	warnings := notCheckedWarnings(issues)
	if len(warnings) != 2 {
		t.Fatalf("want a not-checked warning on the operationId and on the channelPath, got %v", issues)
	}
	for _, w := range warnings {
		if !strings.Contains(w.Message, "3.") && !strings.Contains(w.Message, "2.6.0") {
			t.Errorf("the warning must say only AsyncAPI 3.x is resolved, got %s", w)
		}
	}
}

func TestLintKeepsNotCheckedWarningForRemoteAsyncAPISource(t *testing.T) {
	src := replaceOnce(t, asyncDoc, "url: ./events.asyncapi.yaml", "url: https://events.example.invalid/asyncapi.yaml")
	issues, err := LintFile(t.Context(), writeAsyncProject(t, src, false), oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	warnings := notCheckedWarnings(issues)
	if len(warnings) != 2 {
		t.Fatalf("want a not-checked warning on the operationId and on the channelPath, got %v", issues)
	}
	for _, w := range warnings {
		if msg := strings.ToLower(w.Message); !strings.Contains(msg, "remote") && !strings.Contains(msg, "https") {
			t.Errorf("the warning must say a remote source is not resolved, got %s", w)
		}
	}
}

func TestLintReportsUnparseableAsyncAPIFileOnTheSource(t *testing.T) {
	for name, asyncapi := range map[string]string{
		"unclosed flow sequence": "asyncapi: 3.0.0\noperations: [placeOrder\n",
		"bad indentation":        "asyncapi: 3.0.0\noperations:\n  placeOrder:\n    action: send\n   channel: x\n",
		"tab indentation":        "asyncapi: 3.0.0\noperations:\n\tplaceOrder: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			issues := lintAsync(t, asyncDoc, asyncapi)
			if !hasErrorAt(issues, "sourceDescriptions[events]") {
				t.Errorf("want an error on sourceDescriptions[events], got %v", issues)
			}
		})
	}
}

func hasErrorAt(issues []Issue, path string) bool {
	for _, issue := range issues {
		if issue.Severity == SeverityError && issue.Path == path {
			return true
		}
	}
	return false
}

// An alias bomb expands to 10^9 nodes when followed naively; a cyclic
// alias never ends. Lint must refuse both quickly (rule G4).
func TestLintRejectsHostileAliasesInAsyncAPIFile(t *testing.T) {
	bombAnchors := "x0: &x0 [a, a, a, a, a, a, a, a, a, a]\n"
	for i := 1; i < 9; i++ {
		bombAnchors += fmt.Sprintf("x%d: &x%d [*x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d, *x%d]\n", i, i, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1, i-1)
	}
	asyncapiBody := strings.TrimPrefix(eventsAsyncAPI, "\nasyncapi: 3.0.0\n")
	for name, asyncapi := range map[string]string{
		"bomb at the root": "asyncapi: 3.0.0\n" + bombAnchors + asyncapiBody,
		"bomb inside an operation": "asyncapi: 3.0.0\n" + bombAnchors + asyncapiBody +
			"  bomb:\n    action: send\n    channel: { $ref: '#/channels/orderPlaced' }\n    x-payload: *x8\n",
		"cycle at the root":         eventsAsyncAPI + "x-loop: &loop {self: *loop}\n",
		"cycle inside an operation": replaceOnce(t, eventsAsyncAPI, "  placeOrder:\n    action: send\n", "  placeOrder: &op\n    action: send\n    x-self: *op\n"),
	} {
		t.Run(name, func(t *testing.T) {
			path := writeAsyncProjectWith(t, asyncDoc, asyncapi)
			type result struct {
				issues []Issue
				err    error
			}
			done := make(chan result, 1)
			go func() {
				issues, err := LintFile(context.Background(), path, oasresolver.DefaultRemoteOptions())
				done <- result{issues, err}
			}()
			select {
			case r := <-done:
				if r.err != nil {
					t.Fatal(r.err)
				}
				if !hasErrorAt(r.issues, "sourceDescriptions[events]") {
					t.Errorf("want an alias error on sourceDescriptions[events], got %v", r.issues)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("lint did not return within 10s on a hostile AsyncAPI file")
			}
		})
	}
}

// namesBothActions reports whether an issue at path mentions both
// send and receive, as an action mismatch finding does.
func namesBothActions(issue Issue, path string) bool {
	return strings.HasPrefix(issue.Path, path) && strings.Contains(issue.Message, "send") && strings.Contains(issue.Message, "receive")
}

// The published 1.1 schema refuses action next to operationPath (OAI#657,
// see docs/SPEC_COMPLIANCE.md): the operationPath cases also carry that
// schema error, so they only look at the mismatch finding itself.
func TestLintWarnsWhenStepActionDiffersFromAsyncAPIOperation(t *testing.T) {
	operationPathRef := "operationPath: '{$sourceDescriptions.events.url}#/operations/placeOrder'"
	tests := []struct {
		name, old, replacement, path string
		mismatch                     bool
	}{
		{"operationId, same action", "", "", placeOrderPath, false},
		{"operationId, receive on a send operation", "action: send", "action: receive", placeOrderPath, true},
		{"operationId, send on a receive operation", confirmChannelRef + "\n        action: receive\n        correlationId: $inputs.correlationId",
			"operationId: $sourceDescriptions.events.confirmOrder\n        action: send", confirmOrderPath, true},
		{"operationPath, same action", placeOrderRef, operationPathRef, placeOrderPath, false},
		{"operationPath, receive on a send operation", placeOrderRef + "\n        action: send",
			operationPathRef + "\n        action: receive", placeOrderPath, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := asyncDoc
			if tt.old != "" {
				src = replaceOnce(t, src, tt.old, tt.replacement)
			}
			issues := lintAsync(t, src, eventsAsyncAPI)
			if tt.old == "" {
				for _, issue := range issues {
					t.Errorf("unexpected finding: %s", issue)
				}
			}
			found := false
			for _, issue := range issues {
				if !namesBothActions(issue, tt.path) {
					continue
				}
				switch {
				case !tt.mismatch:
					t.Errorf("same action, want no mismatch finding, got %s", issue)
				case issue.Severity == SeverityWarning:
					found = true
				default:
					t.Errorf("an action mismatch is a warning, not an error: %s", issue)
				}
			}
			if tt.mismatch && !found {
				t.Errorf("want a warning at %s naming both send and receive, got %v", tt.path, issues)
			}
		})
	}
}

// A YAML null action is no action at all: the comparison is skipped, as
// when the operation omits action.
func TestLintSkipsActionComparisonWhenAsyncAPIActionIsNull(t *testing.T) {
	for _, nullForm := range []string{"~", "null", "Null", "NULL", ""} {
		t.Run("action: "+nullForm, func(t *testing.T) {
			asyncapi := replaceOnce(t, eventsAsyncAPI, "  placeOrder:\n    action: send\n", "  placeOrder:\n    action: "+nullForm+"\n")
			for _, issue := range lintAsync(t, asyncDoc, asyncapi) {
				if strings.HasPrefix(issue.Path, placeOrderPath) {
					t.Errorf("a null operation action must not be compared, got %s", issue)
				}
			}
		})
	}
}

func TestLintNamesOpenAPIAndAsyncAPIWhenOperationRefTargetsAnotherSourceType(t *testing.T) {
	src := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
    type: openapi
  - name: other
    url: ./other.arazzo.yaml
    type: arazzo
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        operationPath: '{$sourceDescriptions.other.url}#/paths/~1x/get'
      - stepId: b
        operationId: $sourceDescriptions.other.getX
`
	path, _ := setupArazzoProject(t, src, tinyOpenAPI)
	issues, err := LintFile(t.Context(), path, oasresolver.DefaultRemoteOptions())
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"workflows[wf].steps[a].operationPath", "workflows[wf].steps[b].operationId"} {
		t.Run(field, func(t *testing.T) {
			for _, issue := range issues {
				if issue.Severity != SeverityError || issue.Path != field || !strings.Contains(issue.Message, `"arazzo"`) {
					continue
				}
				if !strings.Contains(issue.Message, "openapi") || !strings.Contains(issue.Message, "asyncapi") {
					t.Errorf("the error must name openapi and asyncapi as the resolvable source types, got %s", issue)
				}
				return
			}
			t.Errorf("want an error at %s on the arazzo source, got %v", field, issues)
		})
	}
}

// Until OAI/Arazzo-Specification#692 settles whose side a step's action
// describes, a mismatch is a possible perspective difference: the spec's
// own 1.1.0 example sends on an operation its AsyncAPI document receives.
func TestLintPresentsActionMismatchAsPerspectiveDifference(t *testing.T) {
	tests := []struct {
		name, old, replacement, path, stepAction, opAction, opID string
	}{
		{"send on a receive operation", confirmChannelRef + "\n        action: receive\n        correlationId: $inputs.correlationId",
			"operationId: $sourceDescriptions.events.confirmOrder\n        action: send", confirmOrderPath, "send", "receive", "confirmOrder"},
		{"receive on a send operation", "action: send", "action: receive", placeOrderPath, "receive", "send", "placeOrder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := lintAsync(t, replaceOnce(t, asyncDoc, tt.old, tt.replacement), eventsAsyncAPI)
			var mismatches []Issue
			for _, issue := range issues {
				if namesBothActions(issue, tt.path) {
					mismatches = append(mismatches, issue)
				}
			}
			if len(mismatches) != 1 {
				t.Fatalf("want exactly one action finding at %s, got %v", tt.path, issues)
			}
			got := mismatches[0]
			if got.Severity != SeverityWarning {
				t.Errorf("an action difference stays a warning, got %s", got)
			}
			for _, part := range []string{
				fmt.Sprintf("%q", tt.stepAction), fmt.Sprintf("%q", tt.opAction),
				tt.opID, `"events"`, "perspective", "Arazzo-Specification#692",
			} {
				if !strings.Contains(got.Message, part) {
					t.Errorf("the action finding must contain %q, got %q", part, got.Message)
				}
			}
		})
	}
}

// actionFindings returns the findings lint reports on the action field
// of the step at stepPath.
func actionFindings(issues []Issue, stepPath string) []Issue {
	var out []Issue
	for _, issue := range issues {
		if issue.Path == stepPath+".action" {
			out = append(out, issue)
		}
	}
	return out
}

// The 1.1 schema's asyncapi-step-object requires action, but a step on
// an asyncapi source also matches the openapi branch; the source type
// is known from sourceDescriptions, so lint warns (action is OPTIONAL
// per the 5.8 preamble, hence not an error).
func TestLintWarnsWhenAsyncAPIOperationStepHasNoAction(t *testing.T) {
	tests := []struct {
		name, src string
	}{
		{"short operationId, single asyncapi source", replaceOnce(t, singleAsyncSourceDoc, "        action: send\n", "")},
		{"qualified operationId", replaceOnce(t, asyncDoc, placeOrderRef+"\n        action: send\n", placeOrderRef+"\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertMissingActionWarning(t, lintAsync(t, tt.src, eventsAsyncAPI), placeOrderPath)
		})
	}
}

// Only the declared source type matters: the warning does not wait for
// the AsyncAPI document to load.
func TestLintWarnsOnMissingActionWithoutLoadingTheAsyncAPIDocument(t *testing.T) {
	noAction := replaceOnce(t, asyncDoc, placeOrderRef+"\n        action: send\n", placeOrderRef+"\n")
	tests := []struct {
		name, src string
	}{
		{"asyncapi file missing", noAction},
		{"remote asyncapi source not fetched", replaceOnce(t, noAction, "url: ./events.asyncapi.yaml", "url: https://events.example.invalid/asyncapi.yaml")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues, err := LintFile(t.Context(), writeAsyncProject(t, tt.src, false), oasresolver.DefaultRemoteOptions())
			if err != nil {
				t.Fatal(err)
			}
			assertMissingActionWarning(t, issues, placeOrderPath)
		})
	}
}

func assertMissingActionWarning(t *testing.T, issues []Issue, stepPath string) {
	t.Helper()
	found := actionFindings(issues, stepPath)
	if len(found) != 1 {
		t.Fatalf("want exactly one finding at %s.action, got %v", stepPath, issues)
	}
	if found[0].Severity != SeverityWarning {
		t.Errorf("a missing action is a warning, not an error: %s", found[0])
	}
	for _, part := range []string{"action", "missing", "asyncapi"} {
		if !strings.Contains(found[0].Message, part) {
			t.Errorf("the missing-action warning must contain %q, got %q", part, found[0].Message)
		}
	}
}

// action only applies to asyncapi steps, and a channelPath step without
// action is already refused by the 1.1 schema: neither gets a new finding.
func TestLintDoesNotRequireActionOutsideAsyncAPIOperationSteps(t *testing.T) {
	openapiOmittedType := `
arazzo: "1.1.0"
info: { title: t, version: "1.0.0" }
sourceDescriptions:
  - name: api
    url: ./openapi.yaml
workflows:
  - workflowId: wf
    steps:
      - stepId: ping
        operationId: ping
        successCriteria:
          - condition: $statusCode == 200
`
	tests := []struct {
		name, src, stepPath string
	}{
		{"openapi step", asyncDoc, "workflows[wf].steps[ping]"},
		{"openapi step, type omitted", openapiOmittedType, "workflows[wf].steps[ping]"},
		{"channelPath step", replaceOnce(t, asyncDoc, confirmChannelRef+"\n        action: receive\n        correlationId: $inputs.correlationId\n", confirmChannelRef+"\n"), confirmOrderPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, err := parser.ParseBytes([]byte(tt.src))
			if err != nil {
				t.Fatal(err)
			}
			if found := actionFindings(lintSemantic(doc), tt.stepPath); len(found) != 0 {
				t.Errorf("want no semantic finding at %s.action, got %v", tt.stepPath, found)
			}
		})
	}
}

// The published 1.1 schema rejects action next to operationPath (OAI#657,
// see docs/SPEC_COMPLIANCE.md): asking for one would trade a warning for
// a schema error, so an operationPath step without action gets nothing.
func TestLintDoesNotRequireActionOnAsyncAPIOperationPathStep(t *testing.T) {
	operationPathRef := "operationPath: '{$sourceDescriptions.events.url}#/operations/placeOrder'"
	src := replaceOnce(t, asyncDoc, placeOrderRef+"\n        action: send\n", operationPathRef+"\n")
	if found := actionFindings(lintAsync(t, src, eventsAsyncAPI), placeOrderPath); len(found) != 0 {
		t.Errorf("want no finding at %s.action on an operationPath step, got %v", placeOrderPath, found)
	}
}
