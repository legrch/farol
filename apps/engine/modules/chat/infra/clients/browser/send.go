package browser

import (
	"unicode/utf8"

	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) Send(r browser.SendCommand) (*clientport.SendResponse, error) {
	v := r.Verification
	expected := browser.VerifySendCommand{
		Binding:            r.Binding,
		Requested:          v.Pinned,
		Required:           v.Required,
		PreviousUserTurnID: v.PreviousUserTurnID,
		PreviousReplyID:    v.PreviousReplyID,
		IntentDigest:       r.IntentDigest,
	}
	if !a.validBinding(r.Binding) || !kerneldigest.Valid(r.IntentDigest) || len(r.Prompt) < 1 || len(r.Prompt) > MaxPromptBytes || !utf8.ValidString(r.Prompt) || !validPrevious(v.PreviousUserTurnID, v.PreviousReplyID) || !browser.ValidVerification(expected, &v) || v.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Invalid
	}
	raw, err := a.call(r, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browser.SentReply)
	if !ok || reply.Binding != r.Binding || reply.VerificationID != v.EvidenceID || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch clientport.SendStatus(reply.Status) {
	case clientport.Submitted, clientport.NotSent, clientport.SendUnknown:
	default:
		return nil, Unsettled
	}
	return &clientport.SendResponse{
		Binding:        r.Binding,
		VerificationID: reply.VerificationID,
		Status:         clientport.SendStatus(reply.Status),
		Code:           reply.Code,
	}, nil
}
