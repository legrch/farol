package settings

import (
	"encoding/json"
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	mutationct "github.com/legrch/farol/modules/computer/contracts/mutation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

// deliveryOutcome keeps a delivery failure's code. Only a failure that proves
// nothing was published or dispatched is refused; everything else is unknown.
func deliveryOutcome(shape string, value any, err error) (*desktop.Outcome, error) {
	if err != nil {
		status, code := "unknown", "settings_delivery_unavailable"
		for _, classified := range []error{delivery.ErrInvalid, delivery.ErrConflict, delivery.ErrConsumed, delivery.ErrFenced, delivery.ErrNotWritten, delivery.ErrNotReady, delivery.ErrCapacity, delivery.ErrEffectUnsettled} {
			if errors.Is(err, classified) {
				code = classified.Error()
				break
			}
		}
		var unsettled *delivery.Unsettled
		switch {
		case errors.As(err, &unsettled):
		case errors.Is(err, delivery.ErrInvalid), errors.Is(err, delivery.ErrConflict), errors.Is(err, delivery.ErrConsumed), errors.Is(err, delivery.ErrNotWritten), errors.Is(err, delivery.ErrCapacity):
			status = "refused"
		}
		return &desktop.Outcome{Status: status, Code: code}, nil
	}
	raw, err := json.Marshal(value)
	if err != nil || wire.Validate(shape, raw) != nil {
		return &desktop.Outcome{Status: "unknown", Code: "settings_delivery_result_invalid"}, nil
	}
	return &desktop.Outcome{Status: "ok", Data: raw}, nil
}

// mutationOutcome maps one Settings mutation result or error to its outcome. A
// mutation, workspace or authority failure keeps its code and is refused, except
// an unknown mutation outcome; any other error is returned unchanged.
func mutationOutcome(value any, err error) (*desktop.Outcome, error) {
	if err == nil {
		return desktop.Result(value, nil)
	}
	var mutation *mutationct.Failure
	var workspace *workspacect.Failure
	var policy *authority.Failure
	code := ""
	switch {
	case errors.As(err, &mutation):
		code = mutation.Code
	case errors.As(err, &workspace):
		code = workspace.Code
	case errors.As(err, &policy):
		code = policy.Code
	default:
		return nil, err
	}
	status := "refused"
	if code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" {
		status = "unknown"
	}
	return &desktop.Outcome{Status: status, Code: code}, nil
}
