package exchange

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// Next hands out the oldest command that still can run, once. The first call says
// that a desktop drives the page.
func (b *Client) Next(ctx context.Context, deadlineMillis uint64) (*client.Handout, error) {
	until, err := instant(deadlineMillis)
	if err != nil {
		return nil, err
	}
	b.attach.Do(func() { close(b.attached) })
	command, err := b.queue.Next(ctx, until)
	if err != nil || command == nil {
		return nil, err
	}
	return &client.Handout{ID: command.ID, Kind: command.Kind, Body: command.Body}, nil
}
