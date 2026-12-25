package connector

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
)

// Gate serializes connector publication IO with the root's host admission
// paths.
type Gate struct{ Publications *publication.Service }

// HoldPublication runs fn while the root's effects gate is held.
func (g Gate) HoldPublication(fn func() error) error {
	_, err := g.Publications.HoldEffects(context.Background(), publication.HoldEffectsCommand{Run: fn})
	return err
}

// RefreshApproval renews through the attached renewal, or through the owner's
// own publication when none is attached.
func (c *Connector) RefreshApproval(ctx context.Context) error {
	return c.refresh(ctx, publication.RefreshCommand{Attached: true})
}

// RefreshSlotApproval renews through the slot's own renewal.
func (c *Connector) RefreshSlotApproval(ctx context.Context, parts *Parts) error {
	return c.refresh(ctx, publication.RefreshCommand{Renewal: parts.Renewal})
}

// AttachRenewal makes the started slot's renewal the root's current one.
func (c *Connector) AttachRenewal(parts *Parts) {
	_, _ = c.Publications.AttachRenewal(context.Background(), publication.AttachRenewalCommand{Renewal: parts.Built, Attached: func() { parts.Renewal = parts.Built }})
}

// DetachRenewal forgets the root renewal scope when it is the closing slot's
// own.
func (c *Connector) DetachRenewal(parts *Parts) {
	if parts != nil {
		_, _ = c.Publications.DetachRenewal(context.Background(), publication.DetachRenewalCommand{Attached: func() *publication.Renewal { return parts.Renewal }})
	}
}

// Renew is one proactive renewal attempt, bounded to five seconds.
func (c *Connector) Renew(ctx context.Context, parts *Parts) error {
	return c.refresh(ctx, publication.RefreshCommand{Renewal: parts.Renewal, Bound: 5 * time.Second})
}

func (c *Connector) refresh(ctx context.Context, cmd publication.RefreshCommand) error {
	_, err := c.Publications.Refresh(ctx, cmd)
	return err
}
