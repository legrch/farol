package folder

import (
	"context"

	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var previewing = invocation.Call[wire.FolderPreviewRequest, *computerv1.FolderPreviewAnswer]{
	Request: "FolderPreviewRequest", Response: "FolderPreviewAnswer", Ended: ended[wire.FolderPreviewRequest],
}

// Preview opens the preview of an edit of the chosen file.
func (s *Server) Preview(ctx context.Context, in *computerv1.FolderPreviewRequest) (*computerv1.FolderPreviewAnswer, error) {
	result, err := s.folders.Preview(ctx, service.PreviewCommand{WorkspaceID: in.GetWorkspaceId(),
		Answer: rules.PickAnswer(in.GetAnswer()), Path: in.GetPath()})
	if err != nil {
		return nil, err
	}
	return s.previewed(ctx, result.Outcome, result.Preview)
}
