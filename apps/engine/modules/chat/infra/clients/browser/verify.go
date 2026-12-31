package browser

import (
	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) VerifySend(r browser.VerifySendRequest) (*browser.SendVerification, error) {
	if !a.validBinding(r.Binding) || !r.Requested.Valid() || !r.Required.Valid(r.Requested) || !kerneldigest.Valid(r.IntentDigest) || !validPrevious(r.PreviousUserTurnID, r.PreviousReplyID) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.VerifySendCommand{Required: requiredFromPort(r.Required), Binding: bindingFromPort(r.Binding), Requested: selectionFromPort(r.Requested), PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.VerifiedReply)
	if !ok {
		return nil, Unsettled
	}
	proof := verificationToPort(reply.Verification)
	if !browser.ValidVerification(r, &proof) || proof.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Unsettled
	}
	return &proof, nil
}
