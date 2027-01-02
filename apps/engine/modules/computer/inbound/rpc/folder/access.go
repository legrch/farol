package folder

import (
	"context"
	"slices"

	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var guiding = invocation.Call[wire.FolderGuideRequest, *computerv1.FolderGuideAnswer]{
	Replay:   func(in *wire.FolderGuideRequest) bool { return in.Commands != nil && *in.Commands == "none" },
	Response: "FolderGuideAnswer",
}

var watching = invocation.Call[wire.FolderObserveGuideRequest, *computerv1.FolderGuideAnswer]{
	Response: "FolderGuideAnswer",
}

// Guide binds the operation the desktop can later observe to the ID spent by Once.
func (s *Server) Guide(ctx context.Context, in *computerv1.FolderGuideRequest) (*computerv1.FolderGuideAnswer, error) {
	if in.GetOperationId() == "" || in.GetOperationId() != invocation.Operation(ctx) || s.guide == nil ||
		!validContinuation(in) {
		return nil, invocation.ErrRequest
	}
	result, err := s.guide.GuideFolder(ctx, guidesvc.GuideFolderCommand{Request: choices(in)})
	if err != nil {
		return nil, err
	}
	return progress(result.Answer), nil
}

// Preserve the distinction between an omitted continuation and an invalid one.
func validContinuation(in *computerv1.FolderGuideRequest) bool {
	if in.Continues == nil {
		return in.PreviousRuntime == nil
	}
	return (in.GetContinues() == "addition" || in.GetContinues() == "removal") &&
		(in.PreviousRuntime == nil || in.GetPreviousRuntime() != "")
}

func choices(in *computerv1.FolderGuideRequest) access.Request {
	return access.Request{
		OperationID:         in.GetOperationId(),
		WorkspaceID:         in.GetWorkspaceId(),
		Access:              in.GetAccess(),
		Commands:            in.GetCommands(),
		PreviousCommands:    in.GetPreviousCommands(),
		CommandGeneration:   in.CommandGeneration,
		FilePolicy:          in.GetFilePolicy(),
		GitHistoryApproved:  in.GitHistoryApproved,
		Generation:          in.GetGeneration(),
		ConnectorGeneration: in.GetConnectorGeneration(),
		FolderIDs:           slices.Clone(in.GetFolderIds()),
		BuildID:             in.GetBuildId(),
		TunnelID:            in.GetTunnelId(),
		Credential:          in.GetCredential(),
		ExecutableSHA256:    in.GetExecutableSha256(),
		SelectedApp:         in.GetSelectedApp(),
		Continues:           in.GetContinues(),
		PreviousRuntime:     in.GetPreviousRuntime(),
	}
}

func progress(answer access.Answer) *computerv1.FolderGuideAnswer {
	return &computerv1.FolderGuideAnswer{
		Status:      "done",
		OperationId: answer.OperationID,
		State:       answer.State,
		Step:        optional(answer.Step),
		Code:        optional(answer.Code),
		WorkspaceId: optional(answer.WorkspaceID),
		Reconnected: answer.Reconnected,
		LeftStopped: answer.LeftStopped,
		Saved:       answer.Saved,
	}
}
