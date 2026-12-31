package process

import (
	"context"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder/command"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// StartCommand starts one connector shell command. It is the owner-bound path
// for connector commands: requests cannot inject a slot, lease, scope, journal
// or replacement producer.
type StartCommand struct {
	OperationID, CallID string
	Input               processdomain.ShellInput
	Full                bool
}

// StartResult is the started original child.
type StartResult struct{ Handle string }

// Start checks the shell input, confirms the slot, projects the audit command
// and starts the selected launch whose seal matches the input.
//
// It joins the current connector, its execution route, the shared
// operation ledger and the durable reservation before ONE selected Dispatch.
// The ledger admits the attempt and the root's claim set claims its ID; any
// later error keeps that attempt consumed, and an error after Dispatch was
// entered is never settled here: only the original child's collection and
// publication can settle it.
func (s starter) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	on := s.on
	c := on.c
	if on.slot != nil && cmd.Full != (on.slot.Commands() == authority.FullCommands) {
		return nil, refuse("PROCESS_ACCESS_MISMATCH")
	}
	if ctx == nil || on.slot == nil || on.selected == nil {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	request, ok := command.New(cmd.Input, cmd.Full)
	if !ok {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if s.confirm == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	if err := s.confirm(ctx); err != nil {
		return nil, err
	}
	in := request.Input()
	// Full commands can print the entire login environment. Keep only the mode.
	var audit output.CommandExcerpt
	if !cmd.Full {
		audit = c.filter(ctx, in.Command)
	}
	if !c.slot(on.slot) || ctx.Err() != nil || !c.valid(cmd.OperationID) || !c.valid(cmd.CallID) {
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
	attempt := newAttempt(on.slot, generation, execution.ParticipantID, audit)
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
				attempt.handle = attempt.service.Handle()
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
	prepared, workspace, err := on.selected(ctx, lease, in)
	switch {
	case err != nil || prepared == nil || workspace == nil && !prepared.Seal().Full:
	case !request.Matches(prepared.Seal()):
		err = refuse("PROCESS_PREPARATION_SCOPE_REFUSED")
	}
	if err != nil || prepared == nil || prepared.Seal().Full != full || workspace == nil && !full {
		err = processdomain.Preparation(err, context.DeadlineExceeded, context.Canceled)
		finish(err, true)
		return nil, err
	}
	var background capability.Execution
	if full {
		background = on.slot.Background(lease)
		if background == nil || background.Binding() != lease.Binding() || !background.Deadline().Equal(lease.Deadline()) {
			err = refuse("PROCESS_UNAVAILABLE")
			finish(err, true)
			return nil, err
		}
	}
	service, err := c.d.Engine.Open(capability.ProcessStart{OperationID: operation, Scope: selected, Lease: lease, Background: background,
		Prepared: prepared, Reservations: reservation})
	if err != nil {
		finish(err, true)
		return nil, err
	}
	blocked := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt.service, attempt.workspace = service, workspace
		attempt.inputOpen = attempt.full && in.KeepStdinOpen
		attempt.startedAt = c.d.Clock.Now().UnixMilli()
		// Retirement or recovery may have begun during preparation.
		blocked = ledger.StartBlocked(*held.State())
	})
	if blocked {
		err = refuse("PROCESS_UNAVAILABLE")
		finish(err, true)
		return nil, err
	}
	handle, err := service.Dispatch(ctx)
	if err != nil {
		handle, err = "", processdomain.Refused(err)
	} else if handle == "" {
		err = uncertain()
	}
	// An operation the journal already held started nothing here. The attempt
	// has no child to collect or settle, and later reads are of the stored
	// result. The caller is still told that the outcome is not known.
	if service.Recorded() {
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
	if draining && service.Started() {
		c.stopForDrain(c.d.Lifetime, attempt)
		err = uncertain()
	}
	// The original child remains owned even when final Dispatch disclosure
	// fails. Its backend-lifetime collector never renews execution or READ.
	go c.collect(attempt, service, operation)
	if err != nil {
		return nil, err
	}
	if !c.valid(handle) {
		return nil, uncertain()
	}
	return &StartResult{Handle: handle}, nil
}

// starter binds the confirmation of one execution to the live slot and its
// shell.
type starter struct {
	on      Slotted
	confirm func(context.Context) error
}

// ForStart binds the confirmation of one execution.
func (on Slotted) ForStart(confirm func(context.Context) error) starter {
	return starter{on: on, confirm: confirm}
}

// filter filters the audit command. Audit is best effort: a slow filter
// must not hold a process start or Quit. Worker capacity is shared with
// terminal projection and stays bounded even if a filter never returns.
func (c *Service) filter(ctx context.Context, value string) output.CommandExcerpt {
	filter := c.d.Filter
	if filter == nil {
		return output.ProjectCommand(value, nil)
	}
	select {
	case c.d.Slots <- struct{}{}:
	default:
		return output.CommandExcerpt{}
	}
	done := make(chan output.CommandExcerpt, 1)
	go func() {
		defer func() { <-c.d.Slots }()
		done <- output.ProjectCommand(value, filter)
	}()
	timer, stop := c.d.Timers.Timer(100 * time.Millisecond)
	defer stop()
	select {
	case command := <-done:
		return command
	case <-ctx.Done():
		return output.CommandExcerpt{}
	case <-timer:
		return output.CommandExcerpt{}
	}
}
