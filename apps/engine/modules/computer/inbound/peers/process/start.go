package process

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type StartRequest struct{ OperationID string }
type StartResponse struct{ OperationID, Handle string }

func (c *Contract) Start(ctx context.Context, request StartRequest) (*StartResponse, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := c.service.Dispatch(ctx, processsvc.DispatchCommand{OperationID: request.OperationID})
	if err != nil {
		return nil, failure(err)
	}
	if out == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_OUTCOME_UNKNOWN", Unknown: true})
	}
	return started(out), nil
}

// started maps one start result; nil stays nil.
func started(out *processsvc.DispatchResult) *StartResponse {
	if out == nil {
		return nil
	}
	return &StartResponse{OperationID: out.OperationID, Handle: out.Handle}
}
