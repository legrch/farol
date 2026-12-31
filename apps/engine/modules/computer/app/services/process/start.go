package process

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// StartCommand starts one selected process. Requests cannot inject a slot,
// lease, scope, journal or replacement producer.
type StartCommand struct {
	KeepStdinOpen       bool
	OperationID, CallID string
	// Audit is the already filtered command the ledger may keep.
	Audit output.CommandExcerpt
}

// StartResult is the started original child.
type StartResult struct{ Response *DispatchResult }

// Start joins the current connector, its execution route, the shared
// operation ledger and the durable reservation before ONE selected Dispatch.
// The ledger admits the attempt and the root's claim set claims its ID; any
// later error keeps that attempt consumed, and an error after Dispatch was
// entered is never settled here: only the original child's collection and
// publication can settle it.
func (s starter) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	on := s.on
	c := on.c
	if !c.slot(on.slot) || ctx == nil || ctx.Err() != nil || !c.valid(cmd.OperationID) || !c.valid(cmd.CallID) || s.choose == nil {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	generation, err := strconv.ParseUint(on.slot.Publication().Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	execution := on.slot.Execution()
	if !identifier(execution.ParticipantID) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	callGeneration, err := strconv.ParseUint(execution.Generation, 10, 64)
	if err != nil || callGeneration > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	full := on.slot.Commands() == authority.FullCommands
	operation := cmd.OperationID
	// Quit can interrupt preparation. Once launched, the native child
	// belongs to the backend lifetime and has a separate Stop.
	ctx, endStart := context.WithCancel(ctx)
	defer endStart()
	attempt := newAttempt(on.slot, generation, execution.ParticipantID, cmd.Audit)
	attempt.full = full
	attempt.endStart = endStart
	decision, err := c.d.Ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: attempt,
		Decide: func(held repo.LedgerHeld[*Attempt]) ledger.Refusal {
			_, exists := held.Attempt(operation)
			return ledger.AdmitConnectorProcess(*held.State(), held.Entries(), exists, held.Len(), attempt.participant, attempt.full)
		}})
	switch {
	case decision == ledger.AtCapacity:
		return nil, refuse("PROCESS_UNAVAILABLE")
	case decision != ledger.Admitted:
		return nil, uncertain()
	}
	draining := false
	finish := func(err error, beforeStart bool) {
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
			attempt.endStart = nil
			if !beforeStart && attempt.service != nil {
				attempt.handle = attempt.service.handle
			}
			draining = held.State().Draining
			held.Finish(operation, ledger.Outcome{Failure: err, Settled: beforeStart})
			if beforeStart {
				close(attempt.collectionDone)
			}
		})
	}
	if err != nil {
		finish(err, true)
		return nil, err
	}
	lease, err := on.slot.Admit(ctx, authority.Shell)
	if err != nil {
		finish(err, true)
		return nil, err
	}
	if lease == nil || lease.Binding().ParticipantID != attempt.participant {
		err = refuse("AUTHORITY_TASK_MISMATCH")
		finish(err, true)
		return nil, err
	}
	// Copy original provenance once and pass the identical value to both owners.
	selected := processdomain.ConnectorScope{ConnectionID: on.slot.ConnectionID(), Host: on.slot.Host(), OwnerID: c.d.OwnerID, ComputerID: c.d.ComputerID,
		CallID: cmd.CallID, ComputerGeneration: generation, Generation: callGeneration}
	c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) { attempt.execution.Origin = selected })
	reservation, err := c.d.Journal.ConnectorProcessReservation(selected)
	if err != nil || reservation == nil {
		err = refuse("PROCESS_UNAVAILABLE")
		finish(err, true)
		return nil, err
	}
	prepared, workspace, err := s.choose(ctx, lease)
	if err != nil || prepared == nil || prepared.Seal().Full != full || workspace == nil && !full {
		err = processdomain.Preparation(err)
		finish(err, true)
		return nil, err
	}
	service, err := NewForConnector(operation, selected, lease, prepared, reservation, c.d.Gate(), c.d.Clock)
	if err != nil {
		finish(err, true)
		return nil, err
	}
	if full {
		owner, ok := on.slot.(interface {
			Background(capability.Execution) capability.Execution
		})
		if ok {
			service.background = owner.Background(lease)
		}
		if service.background == nil || service.background.Binding() != lease.Binding() || !service.background.Deadline().Equal(lease.Deadline()) {
			err = refuse("PROCESS_UNAVAILABLE")
			finish(err, true)
			return nil, err
		}
	}
	blocked := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt.service, attempt.workspace = service, workspace
		attempt.inputOpen = attempt.full && cmd.KeepStdinOpen
		attempt.startedAt = c.d.Clock.Now().UnixMilli()
		// Retirement or recovery may have begun during preparation.
		blocked = ledger.StartBlocked(*held.State())
	})
	if blocked {
		err = refuse("PROCESS_UNAVAILABLE")
		finish(err, true)
		return nil, err
	}
	out, err := service.Dispatch(ctx, DispatchCommand{OperationID: operation})
	if err != nil {
		out, err = nil, processdomain.Refused(err)
	} else if out == nil {
		err = uncertain()
	}
	// An operation the journal already held started nothing here. The attempt
	// has no child to collect or settle, and later reads are of the stored
	// result. The caller is still told that the outcome is not known.
	if service.recorded {
		c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) {
			attempt.earlier, attempt.service, attempt.workspace = true, nil, nil
		})
		finish(err, true)
		return nil, err
	}
	// Once Dispatch was entered, errors can follow durable reservation or
	// dispatch. Even terminal memory observation is not a durable result
	// publication. Keep retirement fenced until the existing repository owns
	// qualified settlement.
	finish(err, false)
	// Drain could not select a child while dispatch was pending. Even a
	// lost start response can leave the original child in our custody.
	if draining && service.started {
		c.stopForDrain(c.d.Lifetime, attempt)
		err = uncertain()
	}
	// The original child remains owned even when final Dispatch disclosure
	// fails. Its backend-lifetime collector never renews execution or READ.
	go c.collect(attempt, service, operation)
	if err != nil {
		return nil, err
	}
	return &StartResult{Response: out}, nil
}

// starter binds one trusted selection to the live slot that admits it.
type starter struct {
	on     Slotted
	choose Selection
}

func (on Slotted) ForStart(choose Selection) starter {
	return starter{on: on, choose: choose}
}
