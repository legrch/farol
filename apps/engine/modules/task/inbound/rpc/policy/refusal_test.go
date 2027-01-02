package policy

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

func TestEachMethodAnswersEveryFailureAlike(t *testing.T) {
	for _, failure := range []error{context.Canceled, errIncomplete, errStatus, errors.New("anything")} {
		for code, refusal := range map[string]func(error) (*envelope.Outcome, error){
			"TASK_MODEL_POLICY_UNAVAILABLE":    unresolved,
			"TASK_MODEL_CATALOGUE_UNAVAILABLE": undescribed,
		} {
			out, err := refusal(failure)
			if err != nil || out.Status != "unavailable" || out.Code != code || out.Data != nil {
				t.Error(failure, out, err)
			}
		}
	}
}
