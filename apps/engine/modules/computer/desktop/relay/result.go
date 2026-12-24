package relay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

var errResultCrossed = errors.New("chat_computer_mutation_result_crossed")

// mutationResult maps the response of one attempt to the wire and refuses one
// that does not answer that attempt's own request.
func mutationResult(attempted capability.RelayOperation, outcome capability.RelayOutcome) (*wire.ComputerMutationResponse, error) {
	invalid := func() (*wire.ComputerMutationResponse, error) {
		return nil, errResultCrossed
	}
	operation, _ := attempted.(*Operation)
	answered, _ := outcome.(Outcome)
	output := answered.Response
	if operation == nil || output == nil {
		return invalid()
	}
	in := operation.request
	if output.OperationID != in.OperationID || output.WorkspaceID != in.WorkspaceID || output.CallID != in.CallID || output.TurnID != in.TurnID || output.Generation != in.Generation {
		return invalid()
	}
	result := &wire.ComputerMutationResponse{OperationId: output.OperationID, WorkspaceId: output.WorkspaceID, CallId: output.CallID, TurnId: output.TurnID, Generation: desktop.Decimal(output.Generation), Phase: output.Phase, Publication: output.Publication}
	switch output.Phase {
	case "completed":
		if output.Receipt == nil || output.Failure != nil {
			return invalid()
		}
		receipt := output.Receipt
		var kind, path string
		var before *string
		switch input := in.Operation.(type) {
		case mutationct.Write:
			kind, path, before = "write", input.RelativePath, input.ExpectedSHA256
			digest := sha256.Sum256([]byte(input.Content))
			if receipt.Replacements != 0 || receipt.Bytes != uint64(len(input.Content)) || receipt.AfterSHA256 != hex.EncodeToString(digest[:]) {
				return invalid()
			}
		case mutationct.Edit:
			kind, path, before = "edit", input.RelativePath, &input.ExpectedSHA256
			// The size and hash of an edited file depend on the old text, which
			// this adapter never sees. The request fixes the count, and the file
			// holds at least every new text, whose line ends may have grown.
			var least int
			for _, edit := range input.Edits {
				least += len(strings.ReplaceAll(edit.NewText, "\r\n", "\n"))
			}
			empty := sha256.Sum256(nil)
			if len(input.Edits) == 0 || uint64(receipt.Replacements) != uint64(len(input.Edits)) || receipt.Bytes < uint64(least) ||
				(receipt.Bytes == 0) != (receipt.AfterSHA256 == hex.EncodeToString(empty[:])) {
				return invalid()
			}
		default:
			return invalid()
		}
		if receipt.Operation != kind || receipt.RelativePath != path || receipt.Bytes > 8*1024*1024 || receipt.Replacements > 256 || (before == nil) != (receipt.BeforeSHA256 == nil) || before != nil && *before != *receipt.BeforeSHA256 {
			return invalid()
		}
		result.Receipt = &wire.ComputerMutationReceipt{Operation: receipt.Operation, RelativePath: receipt.RelativePath, Bytes: desktop.Decimal(receipt.Bytes), Replacements: receipt.Replacements, AfterSHA256: receipt.AfterSHA256}
		if receipt.BeforeSHA256 != nil {
			value := *receipt.BeforeSHA256
			result.Receipt.BeforeSHA256 = &value
		}
	case "failed", "outcome_unknown":
		if output.Receipt != nil || output.Failure == nil || output.Failure.Retry != "never" {
			return invalid()
		}
		if (output.Phase == "outcome_unknown") != (output.Failure.Code == "WORKSPACE_MUTATION_OUTCOME_UNKNOWN") {
			return invalid()
		}
		result.Failure = &wire.ComputerMutationFailure{Code: output.Failure.Code, Source: output.Failure.Source, Retry: output.Failure.Retry}
	default:
		return invalid()
	}
	raw, err := json.Marshal(result)
	if err != nil || wire.Validate("ComputerMutationResponse", raw) != nil || len(raw) > 64*1024 {
		return invalid()
	}
	return result, nil
}
