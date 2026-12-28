package mutation

import (
	"context"
	"errors"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/mutation"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	"github.com/legrch/farol/pkg/envelope"
)

// errRequest is a request that the wire admits and the writes do not.
var errRequest = errors.New("invalid request of a connector write")

// explained is a refused write's error with what explains its code.
type explained struct {
	error
	reason func(code string) string
}

func (e *explained) Unwrap() error { return e.error }

func refusal(err error) (*envelope.Outcome, error) {
	if errors.Is(err, errRequest) {
		return envelope.InvalidRequest()
	}
	outcome, failed := mutationOutcome(err)
	var told *explained
	if errors.As(err, &told) {
		outcome = outcome.WithRefusalReason(told.reason)
	}
	return outcome, failed
}

// ended answers a call that ended before its method began: nothing was done.
func ended[Body any](*Body) error { return context.Canceled }

// mutationOutcome is the outcome of a failed write. An attempt that did not
// settle is unknown whatever its cause says.
func mutationOutcome(err error) (*envelope.Outcome, error) {
	var unsettled *service.Unsettled
	if errors.As(err, &unsettled) {
		return &envelope.Outcome{Status: "unknown", Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN"}, nil
	}
	return classifiedOutcome(err)
}

// classifiedOutcome maps one connector mutation error to its outcome. A
// mutation, workspace or authority failure keeps its code and is refused,
// except an unknown mutation outcome; any other error is returned unchanged.
func classifiedOutcome(err error) (*envelope.Outcome, error) {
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
	return &envelope.Outcome{Status: status, Code: code}, nil
}
