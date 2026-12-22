package openai

import (
	"context"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/approval"
	"github.com/legrch/farol/modules/chat/domain/inference"
)

// SelectedAccountSource is the trusted account owner's current selection fence.
// The callback and nested account grant check are synchronous and perform no IO.
// Implementations serialize the WHOLE callback against account/catalogue change.
// A snapshot or a decoded OAuth identity is not an implementation of this port.
type SelectedAccountSource interface {
	WithSelected(context.Context, inference.Selection, func(approval.AccountObservation) error) error
}

// ConsentFence adapts the existing private Chat account grant, without minting
// grants from token scopes or treating Computer renewal as OAuth consent.
type ConsentFence struct {
	grant     chatport.ConsentGrant
	scope     chatport.AccountScope
	selection inference.Selection
	source    SelectedAccountSource
}

func NewConsentFence(grant chatport.ConsentGrant, scope chatport.AccountScope, selected inference.Selection, source SelectedAccountSource) (*ConsentFence, error) {
	if grant == nil || !grant.Present() || source == nil || !inference.ValidSelection(selected) || scope.ProfileID == "" || scope.BackendGeneration == "" || scope.OwnerID == "" || scope.SessionID == "" {
		return nil, inference.Invalid
	}
	return &ConsentFence{grant: grant, scope: scope, selection: selected, source: source}, nil
}

func (f *ConsentFence) WithCurrent(ctx context.Context, b inference.Binding, inspect func() error) error {
	if f == nil || ctx == nil || inspect == nil || ctx.Err() != nil || b.Selection != f.selection || b.ProfileID != f.scope.ProfileID || b.BackendGeneration != f.scope.BackendGeneration || b.OwnerID != f.scope.OwnerID || b.SessionID != f.scope.SessionID {
		return inference.Withdrawn
	}
	// Neither port's own success proves that consent was checked: only one
	// completed inspection does. A repeated callback never inspects again.
	inspected, current := false, false
	err := f.source.WithSelected(ctx, f.selection, func(observed approval.AccountObservation) error {
		return f.grant.WithCurrent(ctx, f.scope, f.selection.ConsentID, observed, func(approval chatport.AccountApproval) error {
			if inspected || approval.Revision != f.selection.ConsentRevision {
				current = false
				return inference.Withdrawn
			}
			inspected = true
			err := inspect()
			current = err == nil
			return err
		})
	})
	if err != nil || !current {
		return inference.Withdrawn
	}
	return nil
}

var _ chatport.InferenceAuthority = (*ConsentFence)(nil)
