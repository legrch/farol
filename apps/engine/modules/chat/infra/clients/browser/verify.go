package browser

import (
	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) VerifySend(r browser.VerifySendRequest) (*browser.SendVerification, error) {
	if !a.validBinding(r.Binding) || !r.Requested.Valid() || !r.Required.Valid(r.Requested) || !kerneldigest.Valid(r.IntentDigest) || !validPrevious(r.PreviousUserTurnID, r.PreviousReplyID) {
		return nil, Invalid
	}
	raw, err := a.call(browser.VerifySendCommand{Required: r.Required, Binding: r.Binding, Requested: r.Requested, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID, IntentDigest: r.IntentDigest, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browser.VerifiedReply)
	if !ok {
		return nil, Unsettled
	}
	proof := reply.Verification
	if !browser.ValidVerification(r, &proof) || proof.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Unsettled
	}
	return &proof, nil
}
