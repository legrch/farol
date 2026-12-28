package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var preparing = invocation.Call[wire.FolderPrepareRequest, *computerv1.FolderPreviewAnswer]{
	Request: "FolderPrepareRequest", Response: "FolderPreviewAnswer", Ended: ended[wire.FolderPrepareRequest],
}

// Prepare answers the waiting preview, or the folder whose file the desktop has
// to choose. The folder is the one of the document the answer carries, so no
// path travels beside it.
func (s *Server) Prepare(ctx context.Context, in *computerv1.FolderPrepareRequest) (*computerv1.FolderPreviewAnswer, error) {
	result, err := s.folders.Prepare(ctx, service.PrepareCommand{Facts: s.admitted.Facts(), WorkspaceID: in.GetWorkspaceId()})
	if err != nil {
		return nil, err
	}
	return s.previewed(ctx, result.Outcome, result.Preview)
}
