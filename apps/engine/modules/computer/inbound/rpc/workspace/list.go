package workspace

import (
	"context"

	"github.com/legrch/netgex/rpc"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
)

var listing = operation[wire.ComputerListRequest, *computerv1.ListResponse]{
	name:     "List",
	invalid:  "invalid_list_request",
	departed: "native-workspace",
	envelope: unnumbered,
	refusal: func(request *wire.ComputerListRequest, decided *domain.WorkspaceFailure) any {
		return wire.ComputerListRefusal{
			Request: request,
			Code:    decided.Code,
			Source:  decided.Source,
			Retry:   "never",
		}
	},
	result: listResult,
}

// List is the desktop method of the opened list.
func List(opened map[string]rpc.Method) func(Calls, wire.Context) desktopenvelope.Method {
	return serve(opened, "computer.workspace.list", listing)
}

// List lists one folder under the lease of this operation.
func (*Server) List(ctx context.Context, in *computerv1.ListRequest) (*computerv1.ListResponse, error) {
	call, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := call.service.ListEntries(ctx, workspacesvc.ListEntriesQuery{
		Expected:     bindingOf(in),
		WorkspaceID:  in.GetWorkspaceId(),
		RelativePath: in.GetRelativePath(),
	})
	if err != nil {
		return nil, call.answer(err, workspace.Disclosed)
	}
	if !workspace.Names(out.Entries) {
		return nil, errInvalid
	}
	return &computerv1.ListResponse{
		OwnerId:       in.GetOwnerId(),
		SessionId:     in.GetSessionId(),
		TaskId:        in.GetTaskId(),
		TaskEpoch:     in.GetTaskEpoch(),
		ParticipantId: in.GetParticipantId(),
		TurnId:        in.GetTurnId(),
		Generation:    in.GetGeneration(),
		CallId:        in.GetCallId(),
		WorkspaceId:   in.GetWorkspaceId(),
		RelativePath:  in.GetRelativePath(),
		Entries:       out.Entries,
		Truncated:     out.Truncated,
		Unshown:       unshown(out.Unshown),
	}, nil
}

// unshown is what an answer passed over, and nothing where it passed over
// nothing: such an answer carries no counts.
func unshown(counts folder.Unshown) *computerv1.Unshown {
	if counts == (folder.Unshown{}) {
		return nil
	}
	return &computerv1.Unshown{
		Links:        counts.Links,
		HardLinks:    counts.HardLinks,
		Special:      counts.Special,
		Unnamed:      counts.Unnamed,
		TooLarge:     counts.TooLarge,
		NotText:      counts.NotText,
		StoppedEarly: counts.StoppedEarly,
	}
}

func listResult(out *computerv1.ListResponse) (any, error) {
	entries, err := array(out.GetEntries())
	if err != nil {
		return nil, err
	}
	return wire.ComputerListResponse{
		OwnerId:       out.GetOwnerId(),
		SessionId:     out.GetSessionId(),
		TaskId:        out.GetTaskId(),
		TaskEpoch:     desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(),
		TurnId:        out.GetTurnId(),
		Generation:    desktopenvelope.Decimal(out.GetGeneration()),
		CallId:        out.GetCallId(),
		WorkspaceId:   out.GetWorkspaceId(),
		RelativePath:  out.GetRelativePath(),
		Entries:       entries,
		Truncated:     out.GetTruncated(),
		Unshown:       unshownResult(out.GetUnshown()),
	}, nil
}

func unshownResult(counts *computerv1.Unshown) *wire.ComputerUnshown {
	if counts == nil {
		return nil
	}
	return &wire.ComputerUnshown{
		Links:        counts.GetLinks(),
		HardLinks:    counts.GetHardLinks(),
		Special:      counts.GetSpecial(),
		Unnamed:      counts.GetUnnamed(),
		TooLarge:     counts.GetTooLarge(),
		NotText:      counts.GetNotText(),
		StoppedEarly: counts.GetStoppedEarly(),
	}
}
