package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
)

func (a *Client) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	if !a.validLease(r.Lease) || !r.Target.Valid() {
		return nil, Invalid
	}
	raw, err := a.call(bridge.PrepareCommand{Target: targetFromPort(r.Target), Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.PreparedReply)
	if !ok {
		return nil, Unsettled
	}
	b := bindingToPort(reply.Binding)
	if !a.validBinding(b) || b.Lease != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.Readiness(reply.Readiness) {
	case client.Ready, client.OwnerRequired, client.SignInRequired, client.Unavailable:
	default:
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.NewSaved && (reply.Saved || b.ProviderState != browser.ProviderHome) {
		return nil, Unsettled
	}
	if (reply.Readiness == string(client.Ready) || reply.Readiness == string(client.OwnerRequired)) && r.Target.Mode == conversation.OwnedSaved && !reply.Saved {
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.OwnedSaved && (b.ProviderState != browser.ProviderBound || b.ConversationID != r.Target.ConversationID) {
		return nil, Unsettled
	}
	return &client.PrepareResponse{Saved: reply.Saved, Readiness: client.Readiness(reply.Readiness), Binding: b, Code: reply.Code}, nil
}
