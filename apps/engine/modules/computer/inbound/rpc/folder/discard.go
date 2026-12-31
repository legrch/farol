package folder

import (
	"context"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var discarding = invocation.Call[wire.Empty, *computerv1.FolderAnswer]{
	Request: "Empty", Response: "FolderAnswer", Ended: ended[wire.Empty],
}

// Discard drops the pending pick.
func (s *Server) Discard(ctx context.Context, _ *computerv1.FolderDiscardRequest) (*computerv1.FolderAnswer, error) {
	result, err := s.approved.Discard(ctx, foldercap.DiscardCommand{Facts: s.admitted.Facts()})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
