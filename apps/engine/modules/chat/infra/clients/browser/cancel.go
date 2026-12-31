package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

func (a *Client) Cancel(r client.CancelRequest) (*client.CancelResponse, error) {
	if !a.validBinding(r.Binding) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.CancelCommand{Binding: bindingFromPort(r.Binding), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.CancelledReply)
	if !ok || bindingToPort(reply.Binding) != r.Binding || !validCode(reply.Code) {
		return nil, Unsettled
	}
	switch client.CancelStatus(reply.Status) {
	case client.CancelRequested, client.CancelConfirmed, client.AlreadyTerminal, client.CancelUnknown:
	default:
		return nil, Unsettled
	}
	return &client.CancelResponse{Binding: r.Binding, Status: client.CancelStatus(reply.Status), Code: reply.Code}, nil
}
