package process

import (
	"context"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
)

type InputCommand struct {
	OperationID, Handle, InputOperationID string
	Sequence                              uint32
	Text                                  string
	Close                                 bool
}

type InputResult struct{ NextSequence uint32 }

// Input consumes a sequence even if the answer later gets lost. An uncertain
// write permanently fences the pipe without preventing output reads or Stop.
func (on Slotted) Input(ctx context.Context, cmd InputCommand) (*InputResult, error) {
	c := on.c
	if !c.slot(on.slot) || !c.valid(cmd.OperationID) || !c.valid(cmd.Handle) || !c.valid(cmd.InputOperationID) || cmd.InputOperationID == cmd.OperationID ||
		cmd.Sequence == ^uint32(0) || len(cmd.Text) > windowBytes || !utf8.ValidString(cmd.Text) || cmd.Text == "" && !cmd.Close {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	var attempt *Attempt
	var service *Service
	var err error
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		p, _ := original(held, cmd.OperationID)
		switch {
		case ledger.StartBlocked(*held.State()) || p == nil || !p.full || p.handle != cmd.Handle || !p.execution.Origin.BelongsTo(on.slot.ConnectionID()) || p.service == nil || held.Entry(cmd.OperationID).Phase != ledger.Unsettled:
			err = refuse("PROCESS_UNAVAILABLE")
		case p.inputDone != nil || p.inputUnknown || p.cancelUnknown || p.collectionErr != nil || cmd.Sequence < p.sequence:
			err = uncertain()
		case !p.inputOpen || p.sequence != cmd.Sequence || p.cancelling || p.capturing || p.execution.Attempted:
			err = refuse("PROCESS_UNAVAILABLE")
		default:
			attempt, service = p, p.service
			p.inputDone = make(chan struct{})
		}
	})
	if err != nil {
		return nil, err
	}
	sent, known := false, false
	defer c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) {
		if sent {
			attempt.sequence++
			attempt.inputUnknown = !known
			attempt.inputOpen = known && !cmd.Close
		}
		close(attempt.inputDone)
		attempt.inputDone = nil
	})
	if err := on.fullAccess(ctx, nil); err != nil {
		return nil, err
	}
	if err := c.d.Claim(cmd.InputOperationID); err != nil {
		return nil, uncertain()
	}
	// The original execution must still be authorized. A new approval can
	// grant reads of a past result, never extend the original execution.
	if err := service.current(ctx); err != nil {
		return nil, err
	}
	service.gate.Lock()
	child, ok := service.child.(client.ChildInput)
	ready := ok && service.started && service.handle == cmd.Handle && !service.cancelAttempted && !service.uncertain && !service.completed && !service.terminal
	service.gate.Unlock()
	if !ready || ctx.Err() != nil || current(ctx, on.slot, refuse("PROCESS_UNAVAILABLE")) != nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	sent = true
	if child.Input(ctx, cmd.Text, cmd.Close) != nil || current(ctx, on.slot, uncertain()) != nil || ctx.Err() != nil {
		return nil, uncertain()
	}
	known = true
	return &InputResult{NextSequence: cmd.Sequence + 1}, nil
}
