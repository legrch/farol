package browser

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func (a *Client) Prepare(r browser.PrepareCommand) (*clientport.PrepareResponse, error) {
	if !a.validLease(r.Lease) || !r.Target.Valid() {
		return nil, Invalid
	}
	raw, err := a.call(r, r.DeadlineMillis)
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
	switch clientport.Readiness(reply.Readiness) {
	case clientport.Ready, clientport.OwnerRequired, clientport.SignInRequired, clientport.Unavailable:
	default:
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.NewSaved && (reply.Saved || b.Document.ProviderState != turn.ProviderHome) {
		return nil, Unsettled
	}
	if (reply.Readiness == string(clientport.Ready) || reply.Readiness == string(clientport.OwnerRequired)) && r.Target.Mode == conversation.OwnedSaved && !reply.Saved {
		return nil, Unsettled
	}
	if r.Target.Mode == conversation.OwnedSaved && (b.Document.ProviderState != turn.ProviderBound || b.Document.ConversationID != r.Target.ConversationID) {
		return nil, Unsettled
	}
	return &clientport.PrepareResponse{
		Saved:     reply.Saved,
		Readiness: clientport.Readiness(reply.Readiness),
		Binding:   b,
		Code:      reply.Code,
	}, nil
}
