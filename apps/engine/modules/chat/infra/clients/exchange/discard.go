package exchange

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/pkg/exchange"
)

// Discard spends the delivered command an unreadable reply names, so that no
// later reply can answer it. It reports whether there was such a command.
func (b *Client) Discard(id string) bool {
	err := b.queue.Complete(id, func(exchange.Command) (browser.Reply, error) {
		return nil, errReplyInvalid
	})
	return !errors.Is(err, exchange.ErrNotCurrent)
}
