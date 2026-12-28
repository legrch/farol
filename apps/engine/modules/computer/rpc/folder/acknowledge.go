package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var acknowledging = invocation.Call[wire.FolderResultRequest, *computerv1.FolderAnswer]{
	Request: "FolderResultRequest", Response: "FolderAnswer", Ended: ended[wire.FolderResultRequest],
}

// Acknowledge clears the edit whose outcome the owner saw.
func (s *Server) Acknowledge(ctx context.Context, in *computerv1.FolderResultRequest) (*computerv1.FolderAnswer, error) {
	call, done, err := bounded(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer done()
	result, err := s.folders.Acknowledge(call, service.AcknowledgeCommand{Facts: s.admitted.Facts(), OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
