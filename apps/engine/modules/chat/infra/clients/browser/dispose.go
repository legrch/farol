package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) Dispose(r client.DisposeRequest) (*client.DisposeResponse, error) {
	if !a.validLease(r.Lease) {
		return nil, Invalid
	}
	raw, err := a.call(browser.DisposeCommand{Lease: r.Lease, DeadlineMillis: r.DeadlineMillis}, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browser.DisposedReply)
	if !ok || reply.Lease != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	return &client.DisposeResponse{Lease: r.Lease, Confirmed: reply.Confirmed, Code: reply.Code}, nil
}
