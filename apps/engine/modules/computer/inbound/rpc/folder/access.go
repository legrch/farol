package folder

import (
	"context"
	"slices"

	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var guiding = invocation.Call[wire.FolderGuideRequest, *computer.FolderGuideAnswer]{
	Replay:   func(in *wire.FolderGuideRequest) bool { return in.Commands != nil && *in.Commands == "none" },
	Response: "FolderGuideAnswer",
}

var watching = invocation.Call[wire.FolderObserveGuideRequest, *computer.FolderGuideAnswer]{
	Response: "FolderGuideAnswer",
}

// Guide binds the operation the desktop can later observe to the ID spent by Once.
func (s *Server) Guide(ctx context.Context, in *computer.FolderGuideRequest) (*computer.FolderGuideAnswer, error) {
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
func validContinuation(in *computer.FolderGuideRequest) bool {
	if in.Continues == nil {
		return in.PreviousRuntime == nil
	}
	return (in.GetContinues() == "addition" || in.GetContinues() == "removal") &&
		(in.PreviousRuntime == nil || in.GetPreviousRuntime() != "")
}

func choices(in *computer.FolderGuideRequest) access.Request {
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

func progress(answer access.Answer) *computer.FolderGuideAnswer {
	return &computer.FolderGuideAnswer{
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
