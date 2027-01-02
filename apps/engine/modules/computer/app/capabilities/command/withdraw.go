package command

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

// Withdraw closes one client's command admission until an explicit Admit.
// Concurrent callers on the same ledger share the stop and its evidence.
func (r *Capability) Withdraw(ctx context.Context, client identity.Client) error {
	c, err := r.read()
	if err != nil || c.d.Ledger == nil || !client.Valid() {
		return uncertain()
	}
	var withdrawal *ledger.Withdrawal
	var leader bool
	var batch drainBatch
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		withdrawal, leader = held.State().BeginWithdrawal(client)
		if leader {
			batch = collectDrain(held, client)
		}
	})
	if leader {
		collected := c.awaitDrain(ctx, []drainBatch{batch})
		c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
			withdrawal.Confirmed = collected && ctx.Err() == nil && verifyDrain(held, client)
			close(withdrawal.Done)
		})
	} else {
		if ctx == nil {
			return uncertain()
		}
		select {
		case <-withdrawal.Done:
		case <-ctx.Done():
			return uncertain()
		}
	}
	if !withdrawal.Confirmed {
		return uncertain()
	}
	return nil
}
