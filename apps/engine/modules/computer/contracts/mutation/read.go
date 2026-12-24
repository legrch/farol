package mutation

import (
	"context"

	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

type ReadRequest struct {
	OperationID, OwnerID, SessionID, TaskID string
	TaskEpoch                               uint64
	ParticipantID, TurnID                   string
	Generation                              uint64
	CallID, WorkspaceID                     string
	Operation                               Operation
}
type ReadResponse struct {
	OperationID, WorkspaceID, CallID, TurnID string
	Generation                               uint64
	Phase, Publication                       string
	Receipt                                  *Receipt
	Failure                                  *OutcomeFailure
}

func (c *Contract) Read(ctx context.Context, r ReadRequest) (*ReadResponse, error) {
	if c == nil || c.service == nil {
		return nil, boundary(nil)
	}
	out, err := c.service.Read(ctx, app.ReadQuery(toApp(CheckRequest(r))))
	if err != nil || out == nil {
		return nil, boundary(err)
	}
	return (*ReadResponse)(response((*app.ExecuteResult)(out))), nil
}
