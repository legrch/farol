package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var applying = invocation.Call[wire.FolderApplyRequest, *computerv1.FolderMutationAnswer]{
	Response: "FolderMutationAnswer",
}

// Apply makes the previewed edit.
func (s *Server) Apply(ctx context.Context, in *computerv1.FolderApplyRequest) (*computerv1.FolderMutationAnswer, error) {
	call, done, err := bounded(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer done()
	result, err := s.folders.Apply(call, folder.ApplyCommand{OperationID: in.GetOperationId(),
		OldText: in.GetOldText(), NewText: in.GetNewText()})
	if err != nil {
		return nil, err
	}
	return s.mutated(ctx, result.Outcome, result.Mutation, result.Offered)
}
