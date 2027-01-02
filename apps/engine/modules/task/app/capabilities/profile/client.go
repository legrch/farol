package profile

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A bound client belongs to one run. A later publication may refresh its
// authority only for the same scope and the same provider selection.
type bound struct {
	scope task.CurrentBinding
	grant *capabilityport.HandoffGrant
	c     clientport.ProfileClient
}

func (b *bound) matches(in capabilityport.HandoffScope) bool {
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
func (c *Capability) prepare(ctx context.Context, in capabilityport.HandoffScope, slot **bound, route capabilityport.SelectedJournal, auth authority, effects bool) (capabilityport.HandoffTurn, error) {
	if c.d.Closed.Load() {
		return nil, domain.ErrUnavailable
	}
	selected := *slot
	if selected == nil {
		selected = &bound{
			scope: in.Turn,
			grant: in.Grant,
		}
		if err := selected.open(ctx, c, effects); err != nil {
			return nil, err
		}
		defer c.closeUnregistered(ctx, selected.c)
	}
	turn, err := c.d.Turns.Build(capabilityport.BuildParams{
		Route:     route,
		Over:      selected.c,
		Authority: auth,
		Effects:   effects,
	})
	if err != nil {
		return nil, err
	}
	if *slot == nil {
		purpose := handoffRead
		if effects {
			purpose = in.Turn.TaskID
		}
		c.clients[selected.c] = registration{purpose: purpose}
		*slot = selected
	}
	selected.grant = in.Grant
	return turn, nil
}

// open constructs an inert client. The caller registers it after composition.
func (b *bound) open(ctx context.Context, c *Capability, effects bool) error {
	opened, err := c.d.Clients.Open(clientport.OpenParams{
		Selection: b.grant.Selection,
		Grant: func(ctx context.Context, binding task.Binding) error {
			c.d.Gate.Lock()
			grant := b.grant
			c.d.Gate.Unlock()
			return c.asking(grant, "", "").Recheck(ctx, binding)
		},
		Dispatch: func(ctx context.Context, intent task.Intent) error {
			if !effects {
				return domain.ErrUnsupported
			}
			return c.recheckDispatch(ctx, intent, b)
		},
	})
	if err != nil || opened == nil || c.clients[opened].purpose != "" {
		c.closeUnregistered(ctx, opened)
		if errors.Is(err, domain.ErrUnknown) {
			return domain.ErrUnknown
		}
		return domain.ErrUnavailable
	}
	b.c = opened
	return nil
}

func (c *Capability) release(ctx context.Context, attached clientport.ProfileClient) error {
	if attached == nil {
		return nil
	}
	c.d.Gate.Lock()
	entry, registered := c.clients[attached]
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
		return domain.ErrUnavailable
	}
	end := &retirement{done: make(chan struct{})}
	entry.retiring = end
	c.clients[attached] = entry
	c.d.Gate.Unlock()

	end.err = attached.Close(ctx)
	c.d.Gate.Lock()
	if end.err == nil {
		delete(c.clients, attached)
	}
	close(end.done)
	c.d.Gate.Unlock()
	return end.err
}

// Only inert clients can be unregistered. Close them under the gate so the
// lifetime cannot finish before their cleanup, even on a failed Open.
func (c *Capability) closeUnregistered(ctx context.Context, attached clientport.ProfileClient) {
	if attached == nil || c.clients[attached].purpose != "" {
		return
	}
	if err := attached.Close(context.WithoutCancel(ctx)); err != nil {
		c.unclosed = append(c.unclosed, err)
	}
}
