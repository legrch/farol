// Package settings spells the state of the settings document in the contract,
// for the typed adapters whose answers carry it. Composition hands it to them.
package settings

import (
	"context"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Reading is read as an adapter asks it.
func Reading(read func(context.Context) (wire.SettingsDocumentState, error)) func(context.Context) (*computerv1.SettingsState, error) {
	return func(ctx context.Context) (*computerv1.SettingsState, error) {
		shown, err := read(ctx)
		if err != nil {
			return nil, err
		}
		return Message(shown), nil
	}
}

// Message is a state of the wire in the contract.
func Message(state wire.SettingsDocumentState) *computerv1.SettingsState {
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

// Shown is a state of the contract as the wire spells it.
func Shown(state *computerv1.SettingsState) wire.SettingsDocumentState {
	if state == nil {
		return wire.SettingsDocumentState{}
	}
	out := wire.SettingsDocumentState{Sequence: state.Sequence, Document: state.Document, Error: state.Error, Held: state.Held,
		Withheld: state.Withheld, Served: state.Served}
	if p := state.Publication; p != nil {
		out.Publication = &wire.ComputerAuthorityPublication{Fence: p.Fence, StoreRevision: p.StoreRevision,
			SettingsRevision: p.SettingsRevision, Generation: p.Generation, ApprovalDigest: p.ApprovalDigest,
			PublishOperationId: p.PublishOperationId}
	}
	if u := state.Unproven; u != nil {
		out.Unproven = &wire.SettingsDocumentUnproven{ExecutablePath: u.ExecutablePath, ExecutableSha256: u.ExecutableSha256}
	}
	return out
}
