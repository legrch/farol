package workspace

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

var reading = operation[wire.ComputerReadRequest, *computerv1.ReadResponse]{
	name: "Read", invalid: "invalid_read_request", departed: "native-workspace",
	refusal: readRefusal,
	result:  func(out *computerv1.ReadResponse) (any, error) { return readResult(out), nil },
}

// Read is the desktop method of the opened read.
func Read(opened map[string]rpc.Method) func(workspacect.Factory[workspacect.ReadRequest], wire.Context) envelope.Method {
	return serve[workspacect.ReadRequest](opened, "computer.workspace.read", reading)
}

// Read reads one file under the lease of this operation.
func (*Server) Read(ctx context.Context, in *computerv1.ReadRequest) (*computerv1.ReadResponse, error) {
	// The use case gets a request of its own: what the factory changes does not
	// reach it.
	contract, call, err := lease(ctx, readRequest(in))
	if err != nil {
		return nil, err
	}
	out, err := contract.Read(ctx, readRequest(in))
	if err != nil {
		if refused := call.classified(err); refused != nil {
			return nil, refused
		}
		return nil, call.refuse("WORKSPACE_HELPER_FAILED", "contract")
	}
	if out == nil {
		return nil, errMissing
	}
	// A mismatched owner result is unknown, never disclosed as success.
	if out.OwnerID != in.GetOwnerId() || out.SessionID != in.GetSessionId() || out.TaskID != in.GetTaskId() || out.TaskEpoch != in.GetTaskEpoch() ||
		out.ParticipantID != in.GetParticipantId() || out.TurnID != in.GetTurnId() || out.Generation != in.GetGeneration() ||
		out.CallID != in.GetCallId() || out.WorkspaceID != in.GetWorkspaceId() || out.RelativePath != in.GetRelativePath() {
		return nil, errCrossed
	}
	return readResponse(out), nil
}

func readRequest(in *computerv1.ReadRequest) workspacect.ReadRequest {
	request := workspacect.ReadRequest{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration(), CallID: in.GetCallId(), WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath()}
	if in.GetRange() != nil {
		request.Range = &workspacect.Range{Offset: in.GetRange().GetOffset(), Length: in.GetRange().GetLength()}
	}
	return request
}

func readResponse(out *workspacect.ReadResponse) *computerv1.ReadResponse {
	response := &computerv1.ReadResponse{OwnerId: out.OwnerID, SessionId: out.SessionID, TaskId: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantId: out.ParticipantID, TurnId: out.TurnID, Generation: out.Generation, CallId: out.CallID, WorkspaceId: out.WorkspaceID, RelativePath: out.RelativePath,
		Text: out.Text, Bytes: out.Bytes, Sha256: out.SHA256}
	if out.FileSHA256 != "" {
		response.FileSha256 = &out.FileSHA256
	}
	if out.Page != nil {
		response.Page = &computerv1.ReadPage{Offset: out.Page.Offset, Size: out.Page.Size, NextOffset: out.Page.NextOffset}
	}
	return response
}

// readResult is the answer in the bytes the desktop knows: its field order, its
// escaping and its decimal strings are those of the wire, not of protobuf JSON.
func readResult(out *computerv1.ReadResponse) wire.ComputerReadResponse {
	result := wire.ComputerReadResponse{OwnerId: out.GetOwnerId(), SessionId: out.GetSessionId(), TaskId: out.GetTaskId(), TaskEpoch: envelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(), TurnId: out.GetTurnId(), Generation: envelope.Decimal(out.GetGeneration()), CallId: out.GetCallId(), WorkspaceId: out.GetWorkspaceId(), RelativePath: out.GetRelativePath(),
		Text: out.GetText(), Bytes: envelope.Decimal(out.GetBytes()), Sha256: out.GetSha256(), FileSha256: out.FileSha256}
	if out.GetPage() != nil {
		result.Page = &wire.ComputerReadPage{Offset: envelope.Decimal(out.GetPage().GetOffset()), Size: envelope.Decimal(out.GetPage().GetSize())}
		if out.GetPage().NextOffset != nil {
			next := envelope.Decimal(out.GetPage().GetNextOffset())
			result.Page.NextOffset = &next
		}
	}
	return result
}

// readRefusal shows the stage and the reason of a refused path only as the safe
// pair the module published.
func readRefusal(request *wire.ComputerReadRequest, decided *workspacedomain.Failure) any {
	shown := wire.ComputerReadRefusal{Request: request, Code: decided.Code, Source: decided.Source, Retry: "never"}
	if decided.Code == "WORKSPACE_PATH_REFUSED" && decided.Source == "native-workspace" && authority.SafeWorkspaceReadDiagnostic(decided.Stage, decided.Reason) {
		shown.Stage, shown.Reason = &decided.Stage, &decided.Reason
		if len(decided.DiagnosticBinding) == 64 {
			shown.DiagnosticBinding = &decided.DiagnosticBinding
		}
	}
	return shown
}
