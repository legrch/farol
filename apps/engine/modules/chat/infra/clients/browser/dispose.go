package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
)

func (a *Client) Dispose(r client.DisposeRequest) (*client.DisposeResponse, error) {
	if !a.validLease(r.Lease) {
		return nil, Invalid
	}
	raw, err := a.call(bridge.DisposeCommand{Lease: leaseFromPort(r.Lease), DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(bridge.DisposedReply)
	if !ok || leaseToPort(reply.Lease) != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	return &client.DisposeResponse{Lease: r.Lease, Confirmed: reply.Confirmed, Code: reply.Code}, nil
}
