package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// FindSteering answers with the client.TurnFinder contract. An error never carries
// what the host said.
func (c *Client) FindSteering(parent context.Context, input clientport.FindSteeringParams) (*string, error) {
	b, at, messageID := input.Binding, input.Turn, input.MessageID

	ctx, leave, err := c.enter(parent)
	if err != nil {
		return nil, domain.ErrUnknown
	}
	defer leave()
	// Without the witness a message goes out with no ID, so none comes back. Of a
	// Codex that was not asked, that is not known.
	if !selectionclient.ValidMessage(c.message, c.selection) {
		if c.measured {
			return nil, domain.ErrUnsupported
		}
		return nil, domain.ErrUnknown
	}
	if !task.ID(messageID) || b != c.selection.Binding || !at.Complete(task.Codex) || !codex.Identifier(at.ThreadID) || !codex.Identifier(at.TurnID) {
		return nil, domain.ErrUnknown
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return nil, domain.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, at.ThreadID) != nil {
		return nil, domain.ErrUnknown
	}
	found, err := c.namedIn(ctx, at, messageID)
	// One page too large for the transport ended the connection, so the turn is
	// read no further, by no later look either. As in Observe, that is a bound.
	if err != nil && c.connection.oversized.Load() {
		if c.verify(ctx) != nil || c.connection.epoch.Load() != epoch {
			return nil, domain.ErrUnknown
		}
		return nil, nil
	}
	// The pages are not atomic with the membership checked before them.
	if err != nil || readThread(ctx, c.rpc, b, at.ThreadID) != nil || c.current(ctx, epoch) != nil {
		return nil, domain.ErrUnknown
	}
	if found {
		return &messageID, nil
	}
	return nil, nil
}

// namedIn reads a turn's items to their end, or until a user message names the
// sent one. A longer turn is read to the client's bound and counts as not naming
// it: no later look reads further, and the task would keep its folder for good.
func (c *Client) namedIn(ctx context.Context, at task.Reference, messageID string) (bool, error) {
	found, _, err := c.userMessages(ctx, at.ThreadID, at.TurnID, func(id string) bool { return id == messageID })
	return found, err
}
