package exchange

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// FindNext hands out the oldest command that still can run, once. The first call says
// that a desktop drives the page.
func (b *Client) FindNext(ctx context.Context, deadlineMillis uint64) (*clientport.Handout, error) {
	until, err := instant(deadlineMillis)
	if err != nil {
		return nil, err
	}
	b.attach.Do(func() { close(b.attached) })
	command, err := b.queue.Next(ctx, until)
	if err != nil || command == nil {
		return nil, err
	}
	return &clientport.Handout{
		ID:   command.ID,
		Kind: command.Kind,
		Body: command.Body,
	}, nil
}
