package workspace

import (
	"context"
	"strings"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

var listing = operation[wire.ComputerListRequest, *computerv1.ListResponse]{
	name: "List", invalid: "invalid_list_request", departed: "native-workspace", envelope: unnumbered,
	refusal: func(request *wire.ComputerListRequest, decided *workspacedomain.Failure) any {
		return wire.ComputerListRefusal{Request: request, Code: decided.Code, Source: decided.Source, Retry: "never"}
	},
	result: listResult,
}

// List is the desktop method of the opened list.
func List(opened map[string]rpc.Method) func(workspacect.Factory[workspacect.ListRequest], wire.Context) desktopenvelope.Method {
	return serve[workspacect.ListRequest](opened, "computer.workspace.list", listing)
}

// List lists one folder under the lease of this operation.
func (*Server) List(ctx context.Context, in *computerv1.ListRequest) (*computerv1.ListResponse, error) {
	request := listRequest(in)
	contract, call, err := lease(ctx, request)
	if err != nil {
		return nil, err
	}
	out, err := contract.List(ctx, request)
	if err != nil {
		return nil, call.failed(err)
	}
	if out == nil {
		return nil, errMissing
	}
	// A mismatched owner result is unknown, never disclosed as success.
	if request != (workspacect.ListRequest{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID,
		TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath}) {
		return nil, errCrossed
	}
	if !listed(out.Entries) {
		return nil, errInvalid
	}
	return &computerv1.ListResponse{OwnerId: out.OwnerID, SessionId: out.SessionID, TaskId: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantId: out.ParticipantID, TurnId: out.TurnID, Generation: out.Generation, CallId: out.CallID, WorkspaceId: out.WorkspaceID, RelativePath: out.RelativePath,
		Entries: out.Entries, Truncated: out.Truncated, Unshown: unshown(out.Unshown)}, nil
}

func listRequest(in *computerv1.ListRequest) workspacect.ListRequest {
	return workspacect.ListRequest{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration(), CallID: in.GetCallId(), WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()}
}

// listed reports whether entries are names of one folder, each once: a file or
// a folder, which ends with a slash. The schema of the wire does not look into
// this list.
func listed(entries []string) bool {
	if len(entries) > 500 {
		return false
	}
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		name := strings.TrimSuffix(entry, "/")
		if !written(name) || len(name) == 0 || len(name) > 255 || name == "." || name == ".." || strings.ContainsAny(name, "/\\") || strings.ContainsFunc(name, control) || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

func control(r rune) bool { return r < 32 || r == 127 }

// unshown is what an answer passed over, and nothing where it passed over
// nothing: such an answer carries no counts.
func unshown(counts workspacect.Unshown) *computerv1.Unshown {
	if counts == (workspacect.Unshown{}) {
		return nil
	}
	return &computerv1.Unshown{Links: counts.Links, HardLinks: counts.HardLinks, Special: counts.Special, Unnamed: counts.Unnamed,
		TooLarge: counts.TooLarge, NotText: counts.NotText, StoppedEarly: counts.StoppedEarly}
}

func listResult(out *computerv1.ListResponse) (any, error) {
	entries, err := array(out.GetEntries())
	if err != nil {
		return nil, err
	}
	return wire.ComputerListResponse{OwnerId: out.GetOwnerId(), SessionId: out.GetSessionId(), TaskId: out.GetTaskId(), TaskEpoch: desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(), TurnId: out.GetTurnId(), Generation: desktopenvelope.Decimal(out.GetGeneration()), CallId: out.GetCallId(), WorkspaceId: out.GetWorkspaceId(), RelativePath: out.GetRelativePath(),
		Entries: entries, Truncated: out.GetTruncated(), Unshown: unshownResult(out.GetUnshown())}, nil
}

func unshownResult(counts *computerv1.Unshown) *wire.ComputerUnshown {
	if counts == nil {
		return nil
	}
	return &wire.ComputerUnshown{Links: counts.GetLinks(), HardLinks: counts.GetHardLinks(), Special: counts.GetSpecial(), Unnamed: counts.GetUnnamed(),
		TooLarge: counts.GetTooLarge(), NotText: counts.GetNotText(), StoppedEarly: counts.GetStoppedEarly()}
}
