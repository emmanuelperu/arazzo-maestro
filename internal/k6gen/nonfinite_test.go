package k6gen

import (
	"math"
	"testing"

	"github.com/emmanuelperu/arazzo-maestro/internal/model"
)

func TestGenerateNeverSleepsForANonFiniteRetryAfter(t *testing.T) {
	ok200 := []model.SuccessCriterion{{Condition: "$statusCode == 200"}}
	for name, wait := range map[string]float64{"+Inf": math.Inf(1), "-Inf": math.Inf(-1), "NaN": math.NaN()} {
		t.Run(name, func(t *testing.T) {
			wf := model.Workflow{WorkflowID: "wf", Steps: []model.Step{{StepID: "list", OperationID: "listProducts", SuccessCriteria: ok200,
				OnFailure: []model.FailureAction{{Name: "poll", Type: "retry", RetryAfter: wait, RetryLimit: 2, RetryLimitSet: true}}}}}
			out := gen(t, wf, shopSources(t), defaultOpts())
			for _, bad := range []string{"Inf", "Infinity", "NaN"} {
				assertNotContains(t, out, bad)
			}
			assertContains(t, out, "    sleep(0);\n")
		})
	}
}
