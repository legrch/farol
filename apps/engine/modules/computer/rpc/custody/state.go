package custody

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// State is the settings as their owner shows them, in the contract: what the
// answer of a call that may have changed them carries.
func State(read func(context.Context) (wire.SettingsDocumentState, error)) func(context.Context) (*computerv1.SettingsState, error) {
	return func(ctx context.Context) (*computerv1.SettingsState, error) {
		shown, err := read(ctx)
		if err != nil {
			return nil, err
		}
		return message(shown), nil
	}
}

// message is a state of the wire in the contract.
func message(state wire.SettingsDocumentState) *computerv1.SettingsState {
	out := &computerv1.SettingsState{Sequence: state.Sequence, Document: state.Document, Error: state.Error, Held: state.Held,
		Withheld: state.Withheld, Served: state.Served}
	if p := state.Publication; p != nil {
		out.Publication = &computerv1.AuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision,
			SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest,
			PublishOperationId: p.PublishOperationId}
	}
	if u := state.Unproven; u != nil {
		out.Unproven = &computerv1.SettingsUnproven{ExecutablePath: u.ExecutablePath, ExecutableSha256: u.ExecutableSha256}
	}
	return out
}
