package connector

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// proofWait bounds one read of the current slot's proof.
const proofWait = 10 * time.Second

// Proofs is the current slot's answered challenge as the owner of the app
// verification reads it: the host's observation of whatever slot is current.
type Proofs struct{ Connector *Connector }

var _ capability.VerificationProofs = Proofs{}

// Proof observes the slot under its own binding. A slot that changed between
// the two reads refuses the observation.
func (p Proofs) Proof(ctx context.Context) (*capability.VerificationProof, error) {
	ctx, done := context.WithTimeout(ctx, proofWait)
	defer done()
	current, err := p.Connector.Service.CurrentStopBinding(ctx, session.CurrentStopBindingQuery{})
	if err != nil {
		return nil, err
	}
	observed, err := p.Connector.Service.ObserveVerification(ctx, session.ObserveVerificationQuery{Binding: current.Binding})
	if err != nil {
		return nil, err
	}
	disclosed, ok := observed.Disclosure.(Disclosure)
	if !ok || disclosed.state == nil {
		return nil, workspacect.StoreUnavailable()
	}
	return proven(disclosed.state), nil
}

// proven is the one proof a state holds, nil where it holds none or two. A
// catalogue proof is over no folder.
func proven(state *wire.ComputerConnectorVerificationState) *capability.VerificationProof {
	digest := ""
	if state.ReceiptSha256 != nil {
		digest = *state.ReceiptSha256
	}
	switch receipt, catalogue := state.Receipt, state.CatalogueReceipt; {
	case receipt != nil && catalogue == nil:
		workspace := receipt.WorkspaceId
		return &capability.VerificationProof{ChallengeSHA256: receipt.ChallengeSha256, WorkspaceID: &workspace,
			BuildID: receipt.Binding.BuildId, ConnectorGeneration: receipt.Binding.ConnectorGeneration, ReceiptSHA256: digest}
	case catalogue != nil && receipt == nil:
		return &capability.VerificationProof{ChallengeSHA256: catalogue.ChallengeSha256,
			BuildID: catalogue.Binding.BuildId, ConnectorGeneration: catalogue.Binding.ConnectorGeneration, ReceiptSHA256: digest}
	}
	return nil
}
