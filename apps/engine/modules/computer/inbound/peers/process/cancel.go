package process

import (
	"context"

	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type CancelRequest struct{ Handle string }
type CancelResponse struct{ Status CancelStatus }

func (c *Contract) Cancel(ctx context.Context, request CancelRequest) (*CancelResponse, error) {
	if c == nil || c.service == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_UNAVAILABLE"})
	}
	out, err := c.service.Stop(ctx, processsvc.StopCommand{Handle: request.Handle})
	if err != nil {
		return nil, failure(err)
	}
	if out == nil {
		return nil, failure(&processdomain.Failure{Code: "PROCESS_CANCEL_UNKNOWN", Unknown: true})
	}
	return cancelled(out), nil
}

// cancelled maps one cancel acknowledgement; nil stays nil.
func cancelled(out *processsvc.StopResult) *CancelResponse {
	if out == nil {
		return nil
	}
	return &CancelResponse{Status: CancelStatus(out.Status)}
}
