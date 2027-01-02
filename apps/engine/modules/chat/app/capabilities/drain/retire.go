package drain

import (
	"context"
	"errors"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Retire joins and freezes every owner of this run, in the one order retirement
// and a fresh-session close share, and returns Chat's clean retirement. The first
// failed step ends it.
func (c *Capability) Retire(ctx context.Context) (repoport.CleanRetirement, error) {
	d := c.deps
	if err := c.closeOwnWork(); err != nil {
		return nil, err
	}
	err := inOrder(ctx,
		d.Publication.Freeze,
		d.History.Revoke,
		d.Delivery.Freeze,
		d.Processes.Drain,
		d.Mutations.Retire,
		// No context is written after this, or nothing is retired.
		d.Contexts.Seal,
		d.Chat.Freeze,
	)
	if err != nil {
		return nil, err
	}
	if d.Chat.Retire == nil {
		return nil, errUnnamed
	}
	retired, err := d.Chat.Retire(ctx)
	if err != nil {
		return nil, err
	}
	if err := inOrder(ctx, d.Browser.Quiesce, d.Settings.Retire); err != nil {
		return nil, err
	}
	return retired, nil
}

// closeOwnWork ends the handoff and then what Farol does by itself with the
// connection and with the settings, before anything a start or a publication
// would write to is frozen. Its steps are not bound by the caller.
func (c *Capability) closeOwnWork() error {
	d, ctx := c.deps, context.Background()
	if err := d.Handoff.Retire.run(ctx); err != nil {
		return err
	}
	if err := errors.Join(
		d.Guide.Seal.run(ctx),
		d.Local.Stop.run(ctx),
		d.Connection.Close.run(ctx),
		d.Guide.Close.run(ctx),
	); err != nil {
		return err
	}
	return d.Settings.StopOwnWork.run(ctx)
}
