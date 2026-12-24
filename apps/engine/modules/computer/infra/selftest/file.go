package selftest

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	mutationct "github.com/legrch/farol/apps/engine/modules/computer/contracts/mutation"
)

// FileRequest is the connector request of one self-test file write or
// edit: a write carries no expected digest, an edit exactly one text edit.
func FileRequest(r client.SelfTestFileInput) mutationct.ConnectorRequest {
	var op mutationct.Operation = mutationct.Write{RelativePath: r.RelativePath, Content: r.Content}
	if r.Edit {
		op = mutationct.Edit{RelativePath: r.RelativePath, ExpectedSHA256: r.ExpectedSHA256, Edits: []mutationct.TextEdit{{OldText: r.OldText, NewText: r.NewText}}}
	}
	return mutationct.ConnectorRequest{WorkspaceID: r.WorkspaceID, Operation: op}
}

// Outcome is the self-test outcome of one connector response, nil for none.
func Outcome(out *mutationct.ConnectorResponse) *client.SelfTestOutcome {
	if out == nil {
		return nil
	}
	outcome := &client.SelfTestOutcome{OperationID: out.OperationID, Phase: out.Phase, Publication: out.Publication, RelativePath: out.RelativePath, Receipt: out.Receipt != nil}
	if out.Receipt != nil {
		outcome.ReceiptKind, outcome.AfterSHA256 = out.Receipt.Operation, out.Receipt.AfterSHA256
	}
	if out.Failure != nil {
		outcome.FailureCode = out.Failure.Code
	}
	return outcome
}
