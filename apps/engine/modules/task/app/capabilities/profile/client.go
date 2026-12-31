package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A bound client belongs to one run. A later publication may refresh its
// authority only for the same scope and the same provider selection.
type bound struct {
	scope  task.CurrentBinding
	grant  *capability.HandoffGrant
	client clientport.ProfileClient
}

func (b *bound) matches(in capability.HandoffScope) bool {
	return b.scope == in.Turn && b.grant.Selection == in.Grant.Selection
}

// handoffRead marks the observing client among the owned ones.
const handoffRead = "handoff-read"

// handoffEvidence names a client that reads one turn's evidence.
const handoffEvidence = "handoffEvidence"

// A registration stays with the client until its cleanup succeeds. Close
// joins an in-flight retirement and reports its one outcome.
type registration struct {
	purpose   string
	retiring  *retirement
	borrowers int
}

type retirement struct {
	done chan struct{}
	err  error
}

// prepare builds the inert turn under the gate. Only a complete route may
// publish its client. The write guard retains this exact association.
func (c *Capability) prepare(ctx context.Context, in capability.HandoffScope, slot **bound, route repo.SelectedJournal, auth authority, effects bool) (capability.HandoffTurn, error) {
	if c.d.Closed.Load() {
		return nil, task.ErrUnavailable
	}
	selected := *slot
	if selected == nil {
		selected = &bound{scope: in.Turn, grant: in.Grant}
		if err := selected.open(ctx, c, effects); err != nil {
			return nil, err
		}
		defer c.closeUnregistered(ctx, selected.client)
	}
	turn, err := c.d.Turns.Build(route, selected.client, auth, effects)
	if err != nil {
		return nil, err
	}
	if *slot == nil {
		purpose := handoffRead
		if effects {
			purpose = in.Turn.TaskID
		}
		c.clients[selected.client] = registration{purpose: purpose}
		*slot = selected
	}
	selected.grant = in.Grant
	return turn, nil
}

// open constructs an inert client. The caller registers it after composition.
func (b *bound) open(ctx context.Context, c *Capability, effects bool) error {
	client, err := c.d.Clients.Open(b.grant.Selection, func(ctx context.Context, binding task.Binding) error {
		c.d.Gate.Lock()
		grant := b.grant
		c.d.Gate.Unlock()
		return c.asking(grant, "", "").Recheck(ctx, binding)
	}, func(ctx context.Context, intent task.Intent) error {
		if !effects {
			return task.ErrUnsupported
		}
		return c.recheckDispatch(ctx, intent, b)
	})
	if err != nil || client == nil || c.clients[client].purpose != "" {
		c.closeUnregistered(ctx, client)
		if errors.Is(err, task.ErrUnknown) {
			return task.ErrUnknown
		}
		return task.ErrUnavailable
	}
	b.client = client
	return nil
}

func (c *Capability) release(ctx context.Context, client clientport.ProfileClient) error {
	if client == nil {
		return nil
	}
	c.d.Gate.Lock()
	entry, registered := c.clients[client]
	if !registered {
		c.d.Gate.Unlock()
		return nil
	}
	if end := entry.retiring; end != nil {
		c.d.Gate.Unlock()
		<-end.done
		return end.err
	}
	if c.d.Closed.Load() || entry.borrowers != 0 {
		c.d.Gate.Unlock()
		return task.ErrUnavailable
	}
	end := &retirement{done: make(chan struct{})}
	entry.retiring = end
	c.clients[client] = entry
	c.d.Gate.Unlock()

	end.err = client.Close(ctx)
	c.d.Gate.Lock()
	if end.err == nil {
		delete(c.clients, client)
	}
	close(end.done)
	c.d.Gate.Unlock()
	return end.err
}

// Only inert clients can be unregistered. Close them under the gate so the
// lifetime cannot finish before their cleanup, even on a failed Open.
func (c *Capability) closeUnregistered(ctx context.Context, client clientport.ProfileClient) {
	if client == nil || c.clients[client].purpose != "" {
		return
	}
	if err := client.Close(context.WithoutCancel(ctx)); err != nil {
		c.unclosed = append(c.unclosed, err)
	}
}
