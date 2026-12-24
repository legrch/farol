package workspace

import (
	"context"
	"encoding/json"
	"errors"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
	"github.com/legrch/netgex/rpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

var (
	errUnavailable = failure.New(failure.Unavailable, "capability_unavailable")
	errUnasked     = errors.New("Computer read without its caller")
	errMissing     = errors.New("missing Computer result")
	errCrossed     = errors.New("crossed Computer result")
	errInvalid     = errors.New("invalid Computer result")
)

// readCall is what one read carries beside its request: the caller's request
// ID, the admitted body for a refusal, and the factory that takes the lease of
// this one operation. Nothing of it outlives the call.
type readCall struct {
	requestID string
	body      *wire.ComputerReadRequest
	resolve   desktop.ReadFactory
}

type readKey struct{}

// Read is the desktop method of the opened read. It is nil when boot did not
// open it, and then nothing serves the name.
func Read(opened map[string]rpc.Method) func(desktop.ReadFactory, wire.Context) desktop.Method {
	method, ok := opened["computer.workspace.read"]
	if !ok {
		return nil
	}
	// peer must be the incarnation the server was built with. It carries
	// correlation only; no root, grant or home is admitted on this wire.
	return func(resolve desktop.ReadFactory, peer wire.Context) desktop.Method {
		return desktop.Method{Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
			data, err := read(ctx, method, resolve, peer, request)
			if err != nil {
				return desktop.Result(nil, err)
			}
			return &desktop.Outcome{Status: "ok", Data: data}, nil
		}}
	}
}

// read admits the body, calls the method once and bounds its answer. No error
// starts a second call.
func read(ctx context.Context, method rpc.Method, resolve desktop.ReadFactory, peer wire.Context, request desktop.Request) (json.RawMessage, error) {
	if ipc.ValidateJSON(request.Body) != nil || wire.Validate("ComputerReadRequest", request.Body) != nil {
		return nil, refuse(nil, "invalid_read_request", "transport")
	}
	var body wire.ComputerReadRequest
	if err := json.Unmarshal(request.Body, &body); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, refuse(&body, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if resolve == nil {
		return nil, errUnavailable
	}
	// The admitted values are decoded, not the bytes they came in: protobuf JSON
	// refuses spellings of a number that the schema admits.
	admitted, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, readKey{}, readCall{requestID: request.RequestID, body: &body, resolve: resolve})
	message, err := method.Call(ctx, nil, func(in proto.Message) error { return protojson.Unmarshal(admitted, in) })
	if err != nil {
		return nil, err
	}
	output, ok := message.(*computerv1.ReadResponse)
	if !ok {
		return nil, errInvalid
	}
	data, err := json.Marshal(readResult(output))
	if err != nil {
		return nil, err
	}
	// The exact JSON response (including HTML/control escaping and envelope) is
	// bounded before a frame is written. Native byte bounds alone do not suffice.
	encoded, err := json.Marshal(wire.Response{Jsonrpc: "2.0", Id: &request.RequestID, Result: &wire.Outcome{Status: "ok", RequestId: request.RequestID, Context: peer, Data: data}})
	if err != nil {
		return nil, err
	}
	if len(encoded) > ipc.MaxFrameBytes {
		return nil, refuse(&body, "output_bound", "transport")
	}
	if wire.Validate("ComputerReadResponse", data) != nil {
		return nil, errInvalid
	}
	return data, nil
}

// Read takes the lease of this one operation and reads under it. It never
// caches a contract, takes a second lease after a failure, or admits an owner
// from the IDs of the request.
func (service) Read(ctx context.Context, in *computerv1.ReadRequest) (*computerv1.ReadResponse, error) {
	call, ok := ctx.Value(readKey{}).(readCall)
	if !ok {
		return nil, errUnasked
	}
	// The factory gets a request of its own: what it changes reaches neither
	// the use case nor the caller.
	contract, err := call.resolve(ctx, desktop.ReadOperation{RequestID: call.requestID, Input: readRequest(in)})
	if err != nil {
		if refused := classified(call.body, err); refused != nil {
			return nil, refused
		}
		// No other error says whether the admission acted.
		return nil, failure.Wrap(failure.Unknown, "computer_read_unknown", err)
	}
	if contract == nil {
		return nil, errUnavailable
	}
	out, err := contract.Read(ctx, readRequest(in))
	if err != nil {
		if refused := classified(call.body, err); refused != nil {
			return nil, refused
		}
		return nil, refuse(call.body, "WORKSPACE_HELPER_FAILED", "contract")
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
	result := wire.ComputerReadResponse{OwnerId: out.GetOwnerId(), SessionId: out.GetSessionId(), TaskId: out.GetTaskId(), TaskEpoch: desktop.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(), TurnId: out.GetTurnId(), Generation: desktop.Decimal(out.GetGeneration()), CallId: out.GetCallId(), WorkspaceId: out.GetWorkspaceId(), RelativePath: out.GetRelativePath(),
		Text: out.GetText(), Bytes: desktop.Decimal(out.GetBytes()), Sha256: out.GetSha256(), FileSha256: out.FileSha256}
	if out.GetPage() != nil {
		result.Page = &wire.ComputerReadPage{Offset: desktop.Decimal(out.GetPage().GetOffset()), Size: desktop.Decimal(out.GetPage().GetSize())}
		if out.GetPage().NextOffset != nil {
			next := desktop.Decimal(out.GetPage().GetNextOffset())
			result.Page.NextOffset = &next
		}
	}
	return result
}
