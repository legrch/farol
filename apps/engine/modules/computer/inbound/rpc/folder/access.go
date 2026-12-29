package folder

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var guiding = invocation.Call[wire.FolderGuideRequest, *computerv1.FolderGuideAnswer]{
	Request: "FolderGuideRequest", Response: "FolderGuideAnswer", Ended: ended[wire.FolderGuideRequest],
}

var watching = invocation.Call[wire.FolderObserveGuideRequest, *computerv1.FolderGuideAnswer]{
	Request: "FolderObserveGuideRequest", Response: "FolderGuideAnswer", Ended: ended[wire.FolderObserveGuideRequest],
}

// Guide binds the operation the desktop can later observe to the ID spent by Once.
func (s *Server) Guide(ctx context.Context, in *computerv1.FolderGuideRequest) (*computerv1.FolderGuideAnswer, error) {
	if in.GetOperationId() == "" || in.GetOperationId() != invocation.Operation(ctx) || s.admitted.Guide == nil {
		return nil, errRequest
	}
	result, err := s.admitted.Guide.Guide(ctx, guide.GuideCommand{Request: choices(in)})
	if err != nil {
		return nil, err
	}
	return progress(result.Answer), nil
}

func choices(in *computerv1.FolderGuideRequest) access.Request {
	return access.Request{
		OperationID: in.GetOperationId(), WorkspaceID: in.GetWorkspaceId(),
		Access: in.GetAccess(), Commands: in.GetCommands(), FilePolicy: in.GetFilePolicy(),
		GitHistoryApproved: in.GitHistoryApproved, Generation: in.GetGeneration(),
		ConnectorGeneration: in.GetConnectorGeneration(), FolderIDs: slices.Clone(in.GetFolderIds()),
		BuildID: in.GetBuildId(), TunnelID: in.GetTunnelId(), Credential: in.GetCredential(),
		ExecutableSHA256: in.GetExecutableSha256(), SelectedApp: in.GetSelectedApp(),
	}
}

func progress(answer access.Answer) *computerv1.FolderGuideAnswer {
	return &computerv1.FolderGuideAnswer{
		Status: "done", OperationId: answer.OperationID, State: answer.State,
		Step: optional(answer.Step), Code: optional(answer.Code), WorkspaceId: optional(answer.WorkspaceID),
		Reconnected: answer.Reconnected, LeftStopped: answer.LeftStopped,
	}
}
