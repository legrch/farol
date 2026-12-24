package relay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
)

var (
	errFrameBound    = errors.New("chat_computer_frame_bound")
	errOutputInvalid = errors.New("chat_computer_output_invalid")
)

func (a *Adapter) reading() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.ChatComputerRead
		if r.OperationID == "" || envelope.DecodeBody(r, "ChatComputerRead", &in) != nil {
			return envelope.InvalidRequest()
		}
		v, e := a.Read(ctx, r.OperationID, in)
		if e != nil {
			return nil, e
		}
		result, e := envelope.ShapedResult("ChatComputerOutput", v, nil)
		if e != nil {
			return nil, e
		}
		// Nested JSON escaping and the exact common envelope are bounded
		// before the transport writes. A failed bound never creates an ACK.
		operation := r.OperationID
		raw, e := json.Marshal(wire.Response{Jsonrpc: "2.0", Id: &r.RequestID, Result: &wire.Outcome{Status: "ok", RequestId: r.RequestID, Context: a.peer, OperationId: &operation, Data: result.Data}})
		if e != nil || len(raw) > ipc.MaxFrameBytes {
			return nil, errFrameBound
		}
		return result, nil
	}}
}

// Read reads one file for a relay call and returns it with its receipt.
func (a *Adapter) Read(ctx context.Context, operation string, input wire.ChatComputerRead) (*wire.ChatComputerOutput, error) {
	if a == nil || a.owner == nil || ctx == nil || ctx.Err() != nil || !envelope.ValidID(operation) || envelope.ValidateValue("ChatComputerRead", input) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	var sealed *wire.ChatComputerOutput
	_, err := a.owner.Read(ctx, relaysvc.ReadCommand{
		OperationID: operation, Handle: input.HandleId, CallID: input.CallId, WorkspaceID: input.WorkspaceId, RelativePath: input.RelativePath,
		Seal: func(content capability.RelayContent, id string) (capability.RelayReceipt, error) {
			value := wire.ComputerReadResponse{OwnerId: content.OwnerID, SessionId: content.SessionID, TaskId: content.TaskID, TaskEpoch: envelope.Decimal(content.TaskEpoch), ParticipantId: content.ParticipantID, TurnId: content.TurnID, Generation: envelope.Decimal(content.Generation), CallId: content.CallID, WorkspaceId: content.WorkspaceID, RelativePath: content.RelativePath, Text: content.Text, Bytes: envelope.Decimal(content.Bytes), Sha256: content.SHA256}
			raw, err := json.Marshal(value)
			if err != nil || wire.Validate("ComputerReadResponse", raw) != nil || len(raw) > 512*1024 {
				return capability.RelayReceipt{}, errOutputInvalid
			}
			out := issue(id, input, raw)
			if envelope.ValidateValue("ChatComputerOutput", out) != nil {
				return capability.RelayReceipt{}, errOutputInvalid
			}
			sealed = out
			return receipt(out.Receipt), nil
		},
	})
	if err != nil {
		return nil, err
	}
	return sealed, nil
}

// issue binds the exact output bytes to the request that asked for them.
func issue(id string, input wire.ChatComputerRead, raw []byte) *wire.ChatComputerOutput {
	digest := sha256.Sum256(raw)
	return &wire.ChatComputerOutput{Output: string(raw), Receipt: wire.ChatComputerReceipt{ReceiptId: id, HandleId: input.HandleId, CallId: input.CallId, RelayBinding: input.RelayBinding, RequestSHA256: input.RequestSHA256, OutputSHA256: hex.EncodeToString(digest[:]), OutputBytes: envelope.Decimal(uint64(len(raw)))}}
}
