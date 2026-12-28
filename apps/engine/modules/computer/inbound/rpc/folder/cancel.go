package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var cancelling = invocation.Call[wire.FolderCancelRequest, *computerv1.FolderAnswer]{
	Request: "FolderCancelRequest", Response: "FolderAnswer", Ended: ended[wire.FolderCancelRequest],
}

// Cancel drops the waiting preview.
func (s *Server) Cancel(ctx context.Context, in *computerv1.FolderCancelRequest) (*computerv1.FolderAnswer, error) {
	result, err := s.folders.Cancel(ctx, service.CancelCommand{OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
