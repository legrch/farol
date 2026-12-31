package browser

import (
	"unicode/utf8"

	kerneldigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) Send(r client.SendRequest) (*client.SendResponse, error) {
	v := r.Verification
	expected := browser.VerifySendRequest{Binding: r.Binding, Requested: v.Pinned, Required: v.Required, PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: r.IntentDigest}
	if !a.validBinding(r.Binding) || !kerneldigest.Valid(r.IntentDigest) || len(r.Prompt) < 1 || len(r.Prompt) > MaxPromptBytes || !utf8.ValidString(r.Prompt) || !validPrevious(v.PreviousUserTurnID, v.PreviousReplyID) || !browser.ValidVerification(expected, &v) || v.Observed.ObservedAtMillis > a.clock.NowMillis() {
		return nil, Invalid
	}
	raw, err := a.call(bridge.SendCommand{Binding: bindingFromPort(r.Binding), Verification: verificationFromPort(v), IntentDigest: r.IntentDigest, Prompt: r.Prompt, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.SentReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || reply.VerificationID != v.EvidenceID || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.SendStatus(reply.Status) {
	case client.Submitted, client.NotSent, client.SendUnknown:
	default:
		return nil, Unsettled
	}
	return &client.SendResponse{Binding: r.Binding, VerificationID: reply.VerificationID, Status: client.SendStatus(reply.Status), Code: reply.Code}, nil
}
