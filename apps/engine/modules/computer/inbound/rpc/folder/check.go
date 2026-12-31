package folder

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var checking = invocation.Call[wire.FolderCheckRequest, *computerv1.FolderAnswer]{
	Request: "FolderCheckRequest", Response: "FolderAnswer", Ended: ended[wire.FolderCheckRequest],
}

// Check inspects one saved folder.
func (s *Server) Check(ctx context.Context, in *computerv1.FolderCheckRequest) (*computerv1.FolderAnswer, error) {
	result, err := s.approved.Check(ctx, capability.FolderCheckCommand{WorkspaceID: in.GetWorkspaceId(), CheckID: in.GetCheckId()})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
