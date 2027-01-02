package folder

import (
	"context"

	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var discarding = invocation.Call[wire.Empty, *computer.FolderAnswer]{
	Response: "FolderAnswer",
}

// Discard drops the pending pick.
func (s *Server) Discard(ctx context.Context, _ *computer.FolderDiscardRequest) (*computer.FolderAnswer, error) {
	result, err := s.approved.Discard(ctx, foldercap.DiscardCommand{})
	if err != nil {
		return nil, err
	}
	return s.answered(ctx, result.Outcome)
}
