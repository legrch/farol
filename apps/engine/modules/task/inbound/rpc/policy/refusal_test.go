package policy

import (
	"context"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func TestEachMethodAnswersEveryFailureAlike(t *testing.T) {
	left := ended(&wire.TaskModelPolicyRequest{})
	for _, failure := range []error{left, errIncomplete, errStatus, errors.New("anything")} {
		for code, refusal := range map[string]func(error) (*envelope.Outcome, error){
			"TASK_MODEL_POLICY_UNAVAILABLE": unresolved, "TASK_MODEL_CATALOGUE_UNAVAILABLE": undescribed,
		} {
			out, err := refusal(failure)
			if err != nil || out.Status != "unavailable" || out.Code != code || out.Data != nil {
				t.Error(failure, out, err)
			}
		}
	}
	if !errors.Is(left, context.Canceled) {
		t.Fatal(left)
	}
}
