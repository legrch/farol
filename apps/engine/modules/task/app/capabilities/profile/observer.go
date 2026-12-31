package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type observation struct {
	turn     capability.HandoffTurn
	route    repo.SelectedJournal
	selected *bound
	reused   bool
}

func (c *Capability) borrow(ctx context.Context, in capability.HandoffScope) (observation, error) {
	var stale clientport.ProfileClient
	defer func() { _ = c.release(ctx, stale) }()
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	record, _, err := c.serve(in)
	if err != nil {
		return observation{}, err
	}
	if c.observer != nil && !c.observer.matches(in) {
		if c.clients[c.observer.client].borrowers == 0 {
			stale = c.observer.client
		}
		c.observer = nil
	}
	held := observation{route: record.turns[in.Turn].route, reused: c.observer != nil}
	held.turn, err = c.prepare(ctx, in, &c.observer, held.route, c.asking(in.Grant, in.Turn.TaskID, ""), false)
	if err == nil {
		held.selected = c.observer
		entry := c.clients[held.selected.client]
		entry.borrowers++
		c.clients[held.selected.client] = entry
	}
	return held, err
}

// observe runs read once. Reused says that the client was there before.
func (c *Capability) observe(ctx context.Context, in capability.HandoffScope, read func(context.Context, capability.HandoffTurn, repo.SelectedJournal) error) (reused bool, err error) {
	lasting := context.WithoutCancel(ctx)
	held, err := c.borrow(lasting, in)
	if err != nil {
		return held.reused, err
	}
	defer func() { c.giveBack(lasting, held.selected, errors.Is(err, task.ErrUnknown)) }()
	return held.reused, read(ctx, held.turn, held.route)
}

// Only the last borrower retires a detached observer. Close waits for nobody:
// it ends a read that still runs, and release leaves the client to it.
func (c *Capability) giveBack(ctx context.Context, selected *bound, lost bool) {
	c.d.Gate.Lock()
	if lost && c.observer == selected {
		c.observer = nil
	}
	entry := c.clients[selected.client]
	entry.borrowers--
	c.clients[selected.client] = entry
	retire := entry.borrowers == 0 && c.observer != selected
	c.d.Gate.Unlock()
	if retire {
		_ = c.release(ctx, selected.client)
	}
}
