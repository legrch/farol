package process

import (
	"context"
	"errors"
	"strconv"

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
	Audit AuditCommand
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
	// Self-test scratch runs always require the restricted path.
	full := on.slot.Commands() == authority.FullCommands
	if s.run != nil && full {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	operation := cmd.OperationID
	// Quit can interrupt preparation. Once launched, the native child
	// belongs to the backend lifetime and has a separate Stop.
	ctx, endStart := context.WithCancel(ctx)
	defer endStart()
	attempt := newAttempt(on.slot, generation, execution.ParticipantID, cmd.Audit)
	attempt.full = full
	attempt.endStart = endStart
	var owner *ledger.RunToken
	if s.run != nil {
		owner = s.run.Owner
	}
	decision, err := c.d.Ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: attempt, Owner: owner,
		Decide: func(held repo.LedgerHeld[*Attempt]) ledger.Refusal {
			owns := s.run != nil && s.run.Owns()
			// Scratch reserves its admission before its durable prepare. Do not
			// let a Shell start enter between that reservation and the native
			// staging lease.
			staging := s.run != nil && !owns || held.ScratchPending() && !owns
			_, exists := held.Attempt(operation)
			return ledger.AdmitConnectorProcess(*held.State(), staging, held.Entries(), exists, held.Len(), attempt.participant, attempt.full)
		}})
	switch {
	case decision == ledger.Staging || decision == ledger.AtCapacity:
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
		err = Preparation(err)
		finish(err, true)
		return nil, err
	}
	service, err := NewForConnector(operation, selected, lease, prepared, reservation, c.d.Gate(), c.d.Clock)
	if err != nil {
		finish(err, true)
		return nil, err
	}
	if full {
		owner, ok := on.slot.(interface{ Background(Execution) Execution })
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
		out, err = nil, engine(err)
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
	run    *Run
}

func (on Slotted) ForStart(choose Selection, run *Run) starter {
	return starter{on: on, choose: choose, run: run}
}

// Dispatched is the start's acknowledgement; an absent result has none.
func (r *StartResult) Dispatched() *DispatchResult {
	if r == nil {
		return nil
	}
	return r.Response
}

// Preparation classifies a refused preparation. It never discloses an
// underlying message, command, path or source: only these closed facts cross
// the selection wrappers. Uncertain outcomes stay uncertain, and no
// classification grants permission to retry. Classifying twice changes
// nothing.
func Preparation(err error) error {
	code, unsure := "PROCESS_PREPARATION_UNAVAILABLE", false
	var reason processdomain.NativeRefusalReason
	var service *processdomain.Failure
	var denied *authority.Failure
	var native *processdomain.NativeFailure
	switch {
	case errors.As(err, &service) && service != nil:
		code, unsure, reason = service.Code, service.Unknown, service.NativeRefusalReason
	case errors.As(err, &denied) && denied != nil:
		code = denied.Code
	case errors.As(err, &native) && native != nil:
		unsure = native.Unknown
		if native.FilesystemUnsupported {
			code = "PROCESS_FILESYSTEM_UNSUPPORTED"
		}
		if unsure {
			code = "PROCESS_OUTCOME_UNKNOWN"
		}
	case errors.Is(err, context.DeadlineExceeded):
		code = "PROCESS_PREPARATION_DEADLINE"
	case errors.Is(err, context.Canceled):
		code = "PROCESS_CANCELLED"
	}
	switch code {
	case "PROCESS_PREPARATION_UNAVAILABLE", "PROCESS_PREPARATION_POLICY_MISMATCH", "PROCESS_FILESYSTEM_UNSUPPORTED",
		"PROCESS_PREPARATION_WORKSPACE_STALE", "PROCESS_PREPARATION_SCOPE_REFUSED",
		"PROCESS_PREPARATION_DEADLINE", "PROCESS_PREPARATION_AUTHORIZATION_CHANGED",
		"PROCESS_CANCELLED", "PROCESS_NATIVE_REFUSED", "PROCESS_PREPARATION_UNKNOWN", "PROCESS_OUTCOME_UNKNOWN",
		"AUTHORITY_EXPIRED", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH",
		"AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_NETWORK_DENIED",
		"AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_PATH_DENIED",
		"AUTHORITY_MUTATION_OWNERSHIP_DENIED", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		"COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND", "WORKSPACE_REQUEST_CANCELLED":
	default:
		code = "PROCESS_PREPARATION_UNAVAILABLE"
		if unsure {
			code = "PROCESS_OUTCOME_UNKNOWN"
		}
	}
	return &processdomain.Failure{Code: code, Unknown: unsure, NativeRefusalReason: reason}
}
