package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (a *Client) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	if !a.validLease(r.Lease) || !r.Target.Valid() {
		return nil, Invalid
	}
	raw, err := a.call(browser.PrepareCommand{Target: r.Target, Lease: r.Lease, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browser.PreparedReply)
	if !ok {
		return nil, Unsettled
	}
	b := reply.Binding
	if !a.validBinding(b) || b.Reservation != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.Readiness(reply.Readiness) {
	case client.Ready, client.OwnerRequired, client.SignInRequired, client.Unavailable:
	default:
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.NewSaved && (reply.Saved || b.Document.ProviderState != turn.ProviderHome) {
		return nil, Unsettled
	}
	if (reply.Readiness == string(client.Ready) || reply.Readiness == string(client.OwnerRequired)) && r.Target.Mode == conversation.OwnedSaved && !reply.Saved {
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.OwnedSaved && (b.Document.ProviderState != turn.ProviderBound || b.Document.ConversationID != r.Target.ConversationID) {
		return nil, Unsettled
	}
	return &client.PrepareResponse{Saved: reply.Saved, Readiness: client.Readiness(reply.Readiness), Binding: b, Code: reply.Code}, nil
}
