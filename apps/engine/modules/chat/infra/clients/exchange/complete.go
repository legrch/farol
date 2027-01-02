package exchange

import (
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/pkg/exchange"
)

// Complete brings the reply to a command. The queue consumes the call before this
// reads the reply: a malformed or crossed one cannot be corrected by another Send,
// another completion or a later request with the same call ID.
func (b *Client) Complete(params clientport.CompleteParams) error {
	err := b.queue.Complete(params.ID, func(sent exchange.Command) (browser.Reply, error) {
		if params.Kind != sent.Kind {
			return nil, errReplyKindMismatch
		}
		return decode(params.Kind, params.Body)
	})
	if errors.Is(err, exchange.ErrNotCurrent) {
		return errReplyNotCurrent
	}
	return err
}
