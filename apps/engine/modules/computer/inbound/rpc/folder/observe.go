package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var observing = invocation.Call[wire.FolderResultRequest, *computerv1.FolderMutationAnswer]{
	Request: "FolderResultRequest", Response: "FolderMutationAnswer", Ended: ended[wire.FolderResultRequest],
}

// Observe asks what became of the undelivered edit.
func (s *Server) Observe(ctx context.Context, in *computerv1.FolderResultRequest) (*computerv1.FolderMutationAnswer, error) {
	call, done, err := bounded(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer done()
	result, err := s.folders.Observe(call, service.ObserveQuery{Facts: s.admitted.Facts(), OperationID: in.GetOperationId()})
	if err != nil {
		return nil, err
	}
	return s.mutated(ctx, result.Outcome, result.Mutation)
}
