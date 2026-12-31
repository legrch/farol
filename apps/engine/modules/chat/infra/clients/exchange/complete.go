package exchange

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/pkg/exchange"
)

// Complete brings the reply to a command. The queue consumes the call before this
// reads the reply: a malformed or crossed one cannot be corrected by another Send,
// another completion or a later request with the same call ID.
func (b *Client) Complete(id, kind string, body []byte) error {
	err := b.queue.Complete(id, func(sent exchange.Command) (browser.Reply, error) {
		if kind != sent.Kind {
			return nil, errReplyKindMismatch
		}
		return decode(kind, body)
	})
	if errors.Is(err, exchange.ErrNotCurrent) {
		return errReplyNotCurrent
	}
	return err
}
