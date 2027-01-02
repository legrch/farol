package intent

import (
	"context"
	"errors"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
)

// ResolveSelectionCommand resolves one preview's model. Digest is that of the whole
// request.
type ResolveSelectionCommand struct {
	OperationID string
	Receipt     intent.Receipt
	Digest      [32]byte
	Request     intent.Request
}

// ResolveSelectionResult is the preview's one resolved selection.
type ResolveSelectionResult struct {
	Capture intent.Capture
}

// ResolveSelection captures one detached selection for the approved account before
// promotion. An exact replay returns it; a changed request conflicts.
func (r resolution) ResolveSelection(ctx context.Context, cmd ResolveSelectionCommand) (*ResolveSelectionResult, error) {
	s := r.service
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil {
		return nil, domain.IntentRefusal("read_intent_selection_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.withdrawn || c.account == nil || c.accountReceipt == nil {
		return nil, domain.IntentRefusal("read_intent_account_not_approved")
	}
	if c.modelCapture != nil {
		if c.modelInput != cmd.Digest {
			return nil, domain.IntentRefusal("read_intent_selection_conflict")
		}
		return &ResolveSelectionResult{Capture: *c.modelCapture}, nil
	}
	if c.promoted != nil {
		return nil, domain.IntentRefusal("read_intent_already_promoted")
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, domain.IntentRefusal("read_intent_authority_withdrawn")
	}
	catalogue, err := r.catalogue()
	if err != nil {
		return nil, domain.IntentRefusal("read_intent_selection_invalid")
	}
	capture, err := catalogue.Resolve(peerport.ResolveParams{
		Request: cmd.Request,
		Account: c.accountReceipt.PrincipalKey,
	})
	if err != nil {
		return nil, domain.IntentRefusal(err.Error())
	}
	if ctx.Err() != nil {
		return nil, domain.IntentRefusal("read_intent_selection_expired")
	}
	if err = s.deps.Claim.Consume(cmd.OperationID); err != nil {
		return nil, err
	}
	out := *capture
	if !r.valid(out) {
		return nil, domain.IntentRefusal("read_intent_selection_invalid")
	}
	// Retain the detached output and canonical request digest, not another full
	// configuration snapshot per preview. Wire arrays retain order in the digest.
	c.modelInput = cmd.Digest
	c.modelCapture = &out
	// Lost or late publication cannot be upgraded by a fresh resolver attempt.
	active := s.deps.Root.Active(c.fence)
	if ctx.Err() != nil || !active {
		s.deps.Root.Poison()
		return nil, errSelectionUnconfirmed
	}
	return &ResolveSelectionResult{Capture: out}, nil
}

// Resolver captures a selection for one caller.
type Resolver interface {
	ResolveSelection(context.Context, ResolveSelectionCommand) (*ResolveSelectionResult, error)
}

type resolution struct {
	service   *Service
	catalogue func() (peerport.IntentCatalogue, error)
	valid     func(intent.Capture) bool
}

// Previews exposes the root's operations with per-call model resolution.
type Previews struct {
	*Service
}

// Available reports whether this root has an intent owner.
func (p Previews) Available() bool {
	return p.Service != nil
}

// For binds the catalogue supplier and check to one resolution.
// Both run under the effects gate.
func (p Previews) For(catalogue func() (peerport.IntentCatalogue, error), valid func(intent.Capture) bool) Resolver {
	return resolution{p.Service, catalogue, valid}
}

var errSelectionUnconfirmed = errors.New("read_intent_selection_unconfirmed")
