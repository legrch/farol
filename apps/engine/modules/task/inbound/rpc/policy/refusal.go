package policy

import (
	"errors"

	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/pkg/envelope"
)

// errIncomplete is an answer of the owner that lacks what its status promises.
var errIncomplete = errors.New("an incomplete answer of the model policy")

// unresolved answers every failure of a resolution alike: nothing was decided.
func unresolved(error) (*envelope.Outcome, error) {
	return &envelope.Outcome{
		Status: "unavailable",
		Code:   "TASK_MODEL_POLICY_UNAVAILABLE",
	}, nil
}

// undescribed answers every failure of a description alike: nothing is shown.
func undescribed(error) (*envelope.Outcome, error) {
	return &envelope.Outcome{
		Status: "unavailable",
		Code:   policysvc.CatalogueUnavailable,
	}, nil
}
