package relay

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

var errReceiptInvalid = errors.New("chat_computer_receipt_invalid")

func (a *Adapter) writing() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var input wire.ChatComputerWrite
		if r.OperationID == "" || envelope.DecodeBody(r, "ChatComputerWrite", &input) != nil {
			return envelope.InvalidRequest()
		}
		selected := wire.ChatComputerRead{HandleId: input.HandleId, CallId: input.CallId, RelayBinding: input.RelayBinding, RequestSHA256: input.RequestSHA256, WorkspaceId: input.WorkspaceId, RelativePath: input.RelativePath}
		output, err := a.Mutate(ctx, r.OperationID, selected, mutationct.Write{RelativePath: input.RelativePath, Content: input.Content, ExpectedSHA256: input.ExpectedSHA256})
		if err != nil {
			return nil, err
		}
		return envelope.ShapedResult("ChatComputerOutput", output, nil)
	}}
}

func (a *Adapter) editing() envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var input wire.ChatComputerEdit
		if r.OperationID == "" || envelope.DecodeBody(r, "ChatComputerEdit", &input) != nil {
			return envelope.InvalidRequest()
		}
		edits := make([]mutationct.TextEdit, len(input.Edits))
		for i, edit := range input.Edits {
			edits[i] = mutationct.TextEdit{OldText: edit.OldText, NewText: edit.NewText}
		}
		selected := wire.ChatComputerRead{HandleId: input.HandleId, CallId: input.CallId, RelayBinding: input.RelayBinding, RequestSHA256: input.RequestSHA256, WorkspaceId: input.WorkspaceId, RelativePath: input.RelativePath}
		output, err := a.Mutate(ctx, r.OperationID, selected, mutationct.Edit{RelativePath: input.RelativePath, Edits: edits, ExpectedSHA256: input.ExpectedSHA256})
		if err != nil {
			return nil, err
		}
		return envelope.ShapedResult("ChatComputerOutput", output, nil)
	}}
}

// Mutate runs one mutation for a relay call and returns its durable result with
// its receipt. The call names one path, so only a write or an edit of that path
// reaches the owner.
func (a *Adapter) Mutate(ctx context.Context, operation string, input wire.ChatComputerRead, action mutationct.Operation) (*wire.ChatComputerOutput, error) {
	if a == nil || a.owner == nil || ctx == nil || ctx.Err() != nil || !envelope.ValidID(operation) || envelope.ValidateValue("ChatComputerRead", input) != nil || !changes(action, input.RelativePath) {
		return nil, invalid()
	}
	var mapped *wire.ComputerMutationResponse
	var sealed *wire.ChatComputerOutput
	_, err := a.owner.Mutate(ctx, relaysvc.MutateCommand{
		OperationID: operation, Handle: input.HandleId, CallID: input.CallId, WorkspaceID: input.WorkspaceId, Mutation: NewMutation(action),
		Verify: func(attempted capability.RelayOperation, outcome capability.RelayOutcome) error {
			var err error
			mapped, err = mutationResult(attempted, outcome)
			return err
		},
		Seal: func(id string) (capability.RelayReceipt, error) {
			raw, err := json.Marshal(mapped)
			if err != nil {
				return capability.RelayReceipt{}, err
			}
			out := issue(id, input, raw)
			if envelope.ValidateValue("ChatComputerReceipt", out.Receipt) != nil {
				return capability.RelayReceipt{}, errReceiptInvalid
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

// changes reports whether action writes or edits exactly path.
func changes(action mutationct.Operation, path string) bool {
	switch value := action.(type) {
	case mutationct.Write:
		return value.RelativePath == path
	case mutationct.Edit:
		return value.RelativePath == path
	default:
		return false
	}
}
