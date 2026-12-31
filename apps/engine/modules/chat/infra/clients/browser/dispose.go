package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
)

func (a *Client) Dispose(r browser.DisposeCommand) (*browser.DisposedReply, error) {
	if !a.validLease(r.Lease) {
		return nil, Invalid
	}
	raw, err := a.call(r, r.DeadlineMillis)
	if err != nil {
		return nil, err
	}
	reply, ok := raw.(browser.DisposedReply)
	if !ok || reply.Lease != r.Lease || !validCode(reply.Code) {
		return nil, Unsettled
	}
	return &reply, nil
}
