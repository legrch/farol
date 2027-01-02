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
		d.Computer.FreezePublication,
		d.Chat.RevokeHistory,
		d.Computer.FreezeDelivery,
		d.Computer.DrainProcesses,
		d.Computer.RetireMutations,
		// No context is written after this, or nothing is retired.
		d.Chat.SealContexts,
		d.Chat.FreezeAdmissions,
	)
	if err != nil {
		return nil, err
	}
	retired, err := d.Chat.RetireJournal(ctx)
	if err != nil {
		return nil, err
	}
	if err := inOrder(ctx, d.Chat.QuiesceBrowser, d.Computer.RetireSettings); err != nil {
		return nil, err
	}
	return retired, nil
}

// closeOwnWork ends the handoff and then what Farol does by itself with the
// connection and with the settings, before anything a start or a publication
// would write to is frozen. Its steps are not bound by the caller.
func (c *Capability) closeOwnWork() error {
	d, ctx := c.deps, context.Background()
	if err := d.Task.RetireHandoff(ctx); err != nil {
		return err
	}
	if err := errors.Join(
		d.Computer.SealGuide(ctx),
		d.Computer.StopLocalConnector(ctx),
		d.Computer.CloseConnection(ctx),
		d.Computer.CloseGuide(ctx),
	); err != nil {
		return err
	}
	return d.Computer.StopSettingsWork(ctx)
}
