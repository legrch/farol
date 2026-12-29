package session

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Proof observes the slot under its own binding. A slot that changed between
// the two reads refuses the observation.
func (p Proofs) Proof(ctx context.Context) (*capability.VerificationProof, error) {
	ctx, done := p.WithTimeout(ctx, proofWait)
	defer done()
	current, err := p.Sessions.CurrentStopBinding(ctx, CurrentStopBindingQuery{})
	if err != nil {
		return nil, err
	}
	observed, err := p.Sessions.ObserveVerification(ctx, ObserveVerificationQuery{Binding: current.Binding})
	if err != nil {
		return nil, err
	}
	return proven(observed.State), nil
}

// proofWait bounds one read of the current slot's proof.
const proofWait = 10 * time.Second

// ProofSessions is what Proofs asks of the Service.
type ProofSessions interface {
	CurrentStopBinding(context.Context, CurrentStopBindingQuery) (*CurrentStopBindingResult, error)
	ObserveVerification(context.Context, ObserveVerificationQuery) (*ObserveVerificationResult, error)
}

// Proofs is the current slot's answered challenge as the owner of the app
// verification reads it: the host's observation of whatever slot is current.
type Proofs struct {
	Sessions ProofSessions
	// WithTimeout is context.WithTimeout.
	WithTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)
}

var _ capability.VerificationProofs = Proofs{}

// proven is the one proof a state holds, nil where it holds none or two. A
// catalogue proof is over no folder.
func proven(state connector.VerificationState) *capability.VerificationProof {
	digest := ""
	if state.ReceiptSHA256 != nil {
		digest = *state.ReceiptSHA256
	}
	switch receipt, catalogue := state.Receipt, state.CatalogueReceipt; {
	case receipt != nil && catalogue == nil:
		workspace := receipt.WorkspaceID
		return &capability.VerificationProof{ChallengeSHA256: receipt.ChallengeSHA256, WorkspaceID: &workspace,
			BuildID: receipt.Binding.BuildID, ConnectorGeneration: receipt.Binding.ConnectorGeneration, ReceiptSHA256: digest}
	case catalogue != nil && receipt == nil:
		return &capability.VerificationProof{ChallengeSHA256: catalogue.ChallengeSHA256,
			BuildID: catalogue.Binding.BuildID, ConnectorGeneration: catalogue.Binding.ConnectorGeneration, ReceiptSHA256: digest}
	}
	return nil
}
