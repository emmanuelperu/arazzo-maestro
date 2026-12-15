package parser

import (
	"math"
	"testing"
)

func TestParseBytesReadsNonFiniteRetryAfterAsZero(t *testing.T) {
	for _, v := range []string{".inf", ".Inf", ".INF", "+.inf", "+.Inf", "-.inf", "-.Inf", "-.INF", ".nan", ".NaN", ".NAN"} {
		t.Run(v, func(t *testing.T) {
			doc := mustParse(t, `
arazzo: "1.1.0"
workflows:
  - workflowId: wf
    steps:
      - stepId: a
        parameters:
          - name: limit
            in: query
            value: `+v+`
        requestBody:
          payload: { amount: `+v+` }
        onFailure:
          - name: poll
            type: retry
            stepId: a
            retryAfter: `+v+`
`)
			step := doc.Workflows[0].Steps[0]
			if got := step.OnFailure[0].RetryAfter; got != 0 {
				t.Errorf("RetryAfter = %v, want 0 (a non-finite number reads as an unparseable one)", got)
			}
			if f, ok := step.Parameters[0].Value.(float64); ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
				t.Errorf("parameter value = %v, want no non-finite number in the model", f)
			}
			if payload, ok := step.RequestBody.Payload.(map[string]any); ok {
				if f, ok := payload["amount"].(float64); ok && (math.IsInf(f, 0) || math.IsNaN(f)) {
					t.Errorf("payload amount = %v, want no non-finite number in the model", f)
				}
			}
		})
	}
}
