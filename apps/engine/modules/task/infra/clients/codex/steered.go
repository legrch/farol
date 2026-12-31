package codex

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Steered answers with the client.TurnFinder contract. An error never carries
// what the host said.
func (c *Client) Steered(parent context.Context, b task.Binding, at task.Reference, messageID string) (bool, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return false, domain.ErrUnknown
	}
	defer leave()
	// Without the witness a message goes out with no ID, so none comes back. Of a
	// Codex that was not asked, that is not known.
	if !c.message.valid(c.selection) {
		if c.measured {
			return false, domain.ErrUnsupported
		}
		return false, domain.ErrUnknown
	}
	if !task.ID(messageID) || b != c.selection.Binding || !at.Complete(task.Codex) || !codex.Identifier(at.ThreadID) || !codex.Identifier(at.TurnID) {
		return false, domain.ErrUnknown
	}
	if c.verify(ctx) != nil || c.ensure(ctx) != nil {
		return false, domain.ErrUnknown
	}
	epoch := c.connection.epoch.Load()
	if readThread(ctx, c.rpc, b, at.ThreadID) != nil {
		return false, domain.ErrUnknown
	}
	found, err := c.namedIn(ctx, at, messageID)
	// One page too large for the transport ended the connection, so the turn is
	// read no further, by no later look either. As in Observe, that is a bound.
	if err != nil && c.connection.oversized.Load() {
		if c.verify(ctx) != nil || c.connection.epoch.Load() != epoch {
			return false, domain.ErrUnknown
		}
		return false, nil
	}
	// The pages are not atomic with the membership checked before them.
	if err != nil || readThread(ctx, c.rpc, b, at.ThreadID) != nil || c.current(ctx, epoch) != nil {
		return false, domain.ErrUnknown
	}
	return found, nil
}

// namedIn reads a turn's items to their end, or until a user message names the
// sent one. A longer turn is read to the client's bound and counts as not naming
// it: no later look reads further, and the task would keep its folder for good.
func (c *Client) namedIn(ctx context.Context, at task.Reference, messageID string) (bool, error) {
	found, _, err := c.userMessages(ctx, at.ThreadID, at.TurnID, func(id string) bool { return id == messageID })
	return found, err
}
