package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var applying = invocation.Call[wire.FolderApplyRequest, *computerv1.FolderMutationAnswer]{
	Request: "FolderApplyRequest", Response: "FolderMutationAnswer", Ended: ended[wire.FolderApplyRequest],
}

// Apply makes the previewed edit, entered beside the desktop's tasks. Where it
// is not entered nothing is asked of the owner of the folders. A second edit is
// refused before it is entered, as its owner would refuse it: one operation is
// one entry, so a repeated request would end the entry of the edit under way.
func (s *Server) Apply(ctx context.Context, in *computerv1.FolderApplyRequest) (*computerv1.FolderMutationAnswer, error) {
	call, done, err := bounded(ctx, in.GetDeadlineMillis())
	if err != nil {
		return nil, err
	}
	defer done()
	busy := connector.Outcome{Status: connector.RecordRefused, Code: rules.CodeInProgress}
	if !s.editing.TryLock() {
		return s.mutated(ctx, busy, nil)
	}
	defer s.editing.Unlock()
	leave, entered := s.admitted.Enter(in.GetOperationId())
	if !entered {
		return s.mutated(ctx, busy, nil)
	}
	defer leave()
	result, err := s.folders.Apply(call, service.ApplyCommand{Facts: s.admitted.Facts(), OperationID: in.GetOperationId(),
		OldText: in.GetOldText(), NewText: in.GetNewText()})
	if err != nil {
		return nil, err
	}
	return s.mutated(ctx, result.Outcome, result.Mutation)
}
