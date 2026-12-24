package parser

import "testing"

func TestParseMarksStepsOnAsyncAPISources(t *testing.T) {
	const sources = `sourceDescriptions:
  - { name: api, url: ./api.yaml, type: openapi }
  - { name: events, url: ./events.yaml, type: asyncapi }
`
	const asyncOnly = `sourceDescriptions:
  - { name: events, url: ./events.yaml, type: asyncapi }
  - { name: flows, url: ./flows.arazzo.yaml, type: arazzo }
`
	cases := []struct {
		name, sources, target string
		want                  bool
	}{
		{"qualified operationId on asyncapi", sources, "operationId: $sourceDescriptions.events.pay", true},
		{"qualified operationId on openapi", sources, "operationId: $sourceDescriptions.api.pay", false},
		{"source name prefix only", sources, "operationId: $sourceDescriptions.eventsX.pay", false},
		{"operationPath on asyncapi", sources, `operationPath: "{$sourceDescriptions.events.url}#/operations/pay"`, true},
		{"operationPath on openapi", sources, `operationPath: "{$sourceDescriptions.api.url}#/paths/~1pay/post"`, false},
		{"short operationId, single non-arazzo source is asyncapi", asyncOnly, "operationId: pay", true},
		{"short operationId, ambiguous", sources, "operationId: pay", false},
		{"workflowId", asyncOnly, "workflowId: $sourceDescriptions.flows.other", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc, err := ParseBytes([]byte(`arazzo: "1.1.0"
info: { title: t, version: "1" }
workflows:
  - workflowId: w
    steps:
      - stepId: s
        ` + c.target + "\n" + c.sources))
			if err != nil {
				t.Fatal(err)
			}
			step := doc.Workflows[0].Steps[0]
			if step.TargetsAsyncSource != c.want || step.IsAsync() != c.want {
				t.Errorf("TargetsAsyncSource = %v, IsAsync = %v, want %v", step.TargetsAsyncSource, step.IsAsync(), c.want)
			}
		})
	}
}
