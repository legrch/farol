package intent

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/ports/peer"
	intentdomain "github.com/legrch/farol/modules/computer/domain/intent"
)

var errSelectionUnconfirmed = errors.New("read_intent_selection_unconfirmed")

// ResolveCommand resolves one preview's model. Digest is that of the whole
// request. Catalogue reads the host's configured models and Valid checks that a
// capture can be returned; both run under the effects gate. Neither is an
// account grant or a provider observation.
type ResolveCommand struct {
	OperationID string
	Invalid     bool
	Receipt     peer.IntentReceipt
	Digest      [32]byte
	Request     peer.IntentRequest
	Catalogue   func() (peer.IntentCatalogue, error)
	Valid       func(peer.IntentCapture) bool
}

// ResolveResult is the preview's one resolved selection.
type ResolveResult struct{ Capture peer.IntentCapture }

// Resolve captures one detached selection for the approved account before
// promotion. An exact replay returns it; a changed request conflicts.
func (s *Service) Resolve(ctx context.Context, cmd ResolveCommand) (*ResolveResult, error) {
	s.deps.Effects.Lock()
	defer s.deps.Effects.Unlock()
	if ctx == nil || ctx.Err() != nil || cmd.Invalid {
		return nil, intentdomain.Refusal("read_intent_selection_invalid")
	}
	c, err := s.lookup(cmd.Receipt)
	if err != nil {
		return nil, err
	}
	if c.withdrawn || c.accountRevoked || c.account == nil || c.accountReceipt == nil {
		return nil, intentdomain.Refusal("read_intent_account_not_approved")
	}
	if c.modelCapture != nil {
		if c.modelInput != cmd.Digest {
			return nil, intentdomain.Refusal("read_intent_selection_conflict")
		}
		return &ResolveResult{Capture: *c.modelCapture}, nil
	}
	if c.promoted != nil {
		return nil, intentdomain.Refusal("read_intent_already_promoted")
	}
	if !s.deps.Root.Active(c.fence) {
		return nil, intentdomain.Refusal("read_intent_authority_withdrawn")
	}
	catalogue, err := cmd.Catalogue()
	if err != nil {
		return nil, intentdomain.Refusal("read_intent_selection_invalid")
	}
	capture, err := catalogue.Resolve(cmd.Request, c.accountReceipt.PrincipalKey)
	if err != nil {
		return nil, intentdomain.Refusal(err.Error())
	}
	if ctx.Err() != nil {
		return nil, intentdomain.Refusal("read_intent_selection_expired")
	}
	if err = s.deps.Claim(cmd.OperationID); err != nil {
		return nil, err
	}
	out := *capture
	if !cmd.Valid(out) {
		return nil, intentdomain.Refusal("read_intent_selection_invalid")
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
	return &ResolveResult{Capture: out}, nil
}
