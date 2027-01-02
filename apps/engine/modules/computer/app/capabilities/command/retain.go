package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// retain captures and publishes the original attempt's terminal result once.
// Publication has no current-connector dependency and grants no disclosure.
// Reconnect still needs a fresh admitted READ and physical checks.
func (original *Attempt) retain(ctx context.Context, c *call, operation string) error {
	if !c.ready() {
		return refuse("PROCESS_UNAVAILABLE")
	}
	var service capabilityport.Process
	for {
		var err error
		var done <-chan struct{}
		waiting := false
		// One transition waits for input and cancellation and claims capture.
		c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
			record := held.Attempt(operation)
			switch {
			case original != nil && record != nil && record.Value == original && original.inputDone != nil:
				waiting, done = true, original.inputDone
			case original != nil && record != nil && record.Value == original && original.cancelling:
				waiting, done = true, original.cancelDone
			case held.State().Frozen || original == nil || record == nil || record.Value != original || held.Entry(operation).Phase == ledger.Pending ||
				original.cancelUnknown || original.collectionErr != nil || !original.hasService():
				err = refuse("PROCESS_UNAVAILABLE")
			case original.capturing || original.execution.Attempted:
				err = refuse("PROCESS_RESULT_ATTEMPT_CONSUMED")
			default:
				service = original.service
				original.capturing = true
			}
		})
		if err != nil {
			return err
		}
		if !waiting {
			break
		}
		if done == nil {
			return uncertain()
		}
		select {
		case <-done:
		case <-ctx.Done():
			return uncertain()
		}
	}
	result, err := service.Capture(ctx)
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		record := held.Attempt(operation)
		switch {
		case err != nil:
			original.capturing = false
		case held.State().Frozen || ctx.Err() != nil || record == nil || record.Value != original ||
			original.cancelling || original.cancelUnknown || original.collectionErr != nil ||
			!original.execution.Capture(operation, *result):
			original.capturing = false
			err = uncertain()
		default:
			original.publicationDone = make(chan struct{})
		}
	})
	if err != nil {
		return err
	}
	// Publication is outside current-owner/app/ledger gates. The retained copy
	// survives any late error, but visible stored bytes cannot settle a lost ACK.
	digest, err := c.d.Journal.PublishProcessTerminal(ctx, result.Clone())
	c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		defer close(original.publicationDone)
		original.capturing = false
		record := held.Attempt(operation)
		if err != nil || ctx.Err() != nil || held.State().Frozen || record == nil || record.Value != original ||
			original.cancelling || original.cancelUnknown || original.collectionErr != nil || !original.execution.Acknowledge(digest) {
			err = uncertain()
			if record != nil && record.Value == original {
				held.Fail(repoport.FailParams{
					ID:  operation,
					Err: err,
				})
			}
			return
		}
		held.Settle(repoport.SettleParams{
			ID:      operation,
			Settled: !original.inputUnknown && result.Observation.GroupCleanup == process.CleanupConfirmed,
		})
	})
	if err != nil {
		return err
	}
	go c.release(original, operation, digest, *result)
	return nil
}

// collect is the one waiter of the original attempt. It waits the SAME
// child's existing completion notification, not a PID, a new command or
// another Wait. The backend lifetime survives a request timeout and connector
// replacement. No external READ, authority renewal, polling or automatic
// cancellation occurs.
func (c *call) collect(p *Attempt, service capabilityport.Process, operation string) {
	var err error
	defer c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
		record := held.Attempt(operation)
		if err != nil && (record == nil || record.Value != p || held.Entry(operation).Phase != ledger.Settled) {
			p.collectionErr = uncertain()
			if record != nil && record.Value == p {
				held.Fail(repoport.FailParams{
					ID:  operation,
					Err: p.collectionErr,
				})
			}
		}
		close(p.collectionDone)
	})
	// The engine is passed in: a publication by another owner releases it.
	if err = service.Wait(c.d.Lifetime); err != nil {
		return
	}
	// Claiming capture waits an original in-flight cancel ACK under the same
	// ledger transition; there is no gap in which a new cancel can slip past it.
	err = p.retain(c.d.Lifetime, c, operation)
}
