package command

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

var _ capabilityport.FencedReader = (*guard)(nil)

// guard reconciles the append-only operation ledger INSIDE the READ lease's
// snapshots, without nesting another host gate. Any original owner beats
// cold disk bytes; a live read also observes publication uncertainty raised
// during its IO.
type guard struct {
	capabilityport.ProcessReader
	c         *call
	operation string
	original  *Attempt
}

func (c *call) guard(reader capabilityport.ProcessReader, operation string, original *Attempt) *guard {
	return &guard{
		ProcessReader: reader,
		c:             c,
		operation:     operation,
		original:      original,
	}
}

// current runs with the ledger Gate held. Only the original, still-running
// publication has a wait witness. A finished attempt without its ACK stays
// unknown.
func (g *guard) current(held repoport.LedgerHeld[*Attempt]) (<-chan struct{}, error) {
	attempt, exists := original(held, g.operation)
	entry := held.Entry(g.operation)
	p := g.original
	if p == nil && exists && foreign(entry, attempt, g.ConnectorScope().Host.Client) {
		return nil, refuse("PROCESS_RESULT_UNAVAILABLE")
	}
	// A record that left memory during the read was published and settled.
	if p == nil && exists || p != nil && !entry.Rested && (attempt != p || entry.Phase == ledger.Pending || p.cancelUnknown || p.collectionErr != nil) {
		return nil, uncertain()
	}
	if p != nil && p.execution.Unacknowledged() {
		if p.capturing && p.publicationDone != nil {
			return p.publicationDone, nil
		}
		return nil, uncertain()
	}
	return nil, nil
}

func (g *guard) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	for {
		var fence error
		var pending <-chan struct{}
		err := g.ProcessReader.WithSnapshot(ctx, repoport.WithSnapshotParams{
			ParticipantID: participant,
			Inspect: func(snapshot authority.Snapshot) error {
				var err error
				g.c.d.Ledger.WithGate(func(held repoport.LedgerHeld[*Attempt]) {
					pending, fence = g.current(held)
					switch {
					case fence != nil:
						err = fence
					case pending != nil:
						err = refuse("PROCESS_PUBLICATION_PENDING")
					default:
						// inspect is value-only. Serialize it with the publication
						// transition; it runs exactly once, never replayed after
						// waiting.
						err = inspect(snapshot)
					}
				})
				return err
			},
		})
		// Preserve the ledger classification across the execution adapter.
		if fence != nil {
			return fence
		}
		if pending == nil {
			return err
		}
		if err := g.wait(ctx, pending); err != nil {
			return err
		}
		// Re-enter the SAME admitted lease after releasing all gates to wait.
		// This checks withdrawal and expiry without renewing authority or IO.
	}
}

func (g *guard) wait(ctx context.Context, done <-chan struct{}) error {
	remaining := g.Deadline().Sub(g.c.d.Clock.Now())
	if remaining <= 0 {
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	timer, stop := g.c.d.Timers.Timer(remaining)
	defer stop()
	select {
	case <-ctx.Done():
		return refuse("PROCESS_CANCELLED")
	case <-timer:
		return authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	case <-done:
		return nil
	}
}

// Check reconciles the ledger once more under the reader.
func (g *guard) Check(ctx context.Context) error {
	called := 0
	err := g.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: g.Binding().ParticipantID,
		Inspect:       func(authority.Snapshot) error { called++; return nil },
	})
	if err != nil {
		return err
	}
	if called != 1 {
		return refuse("PROCESS_UNAVAILABLE")
	}
	return nil
}
