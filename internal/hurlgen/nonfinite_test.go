package hurlgen

import (
	"math"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func TestGenerateNeverWaitsForANonFiniteRetryAfter(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	for name, wait := range map[string]float64{"+Inf": math.Inf(1), "-Inf": math.Inf(-1), "NaN": math.NaN()} {
		t.Run(name, func(t *testing.T) {
			out := generateHostile(t, model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "wait", OperationID: "getItem", SuccessCriteria: ok200,
				OnFailure: []model.FailureAction{{Name: "poll", Type: "retry", RetryAfter: wait, RetryLimit: 2, RetryLimitSet: true}}}}})
			for _, bad := range []string{"Inf", "Infinity", "NaN"} {
				assertNotContains(t, out, bad)
			}
			assertContains(t, out, "retry: 2\nretry-interval: 0ms\n")
		})
	}
}
