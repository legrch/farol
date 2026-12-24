package process

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/ledger"
)

// StartCommand starts one selected process on the live slot. Requests cannot
// inject a lease, scope, journal or replacement producer.
type StartCommand struct {
	Slot                capability.Slot
	OperationID, CallID string
	Select              Selection
	// Audit is the already filtered command the ledger may keep.
	Audit AuditCommand
	Run   *Run
}

// StartResult is the started original child.
type StartResult struct{ Response *DispatchResult }

// Dispatched is the start's acknowledgement; an absent result has none.
func (r *StartResult) Dispatched() *DispatchResult {
	if r == nil {
		return nil
	}
	return r.Response
}

// Start joins the current connector, its execution route, the shared
// operation ledger and the durable reservation before ONE selected Dispatch.
// The ledger admits the attempt and the root's claim set claims its ID; any
// later error keeps that attempt consumed, and an error after Dispatch was
// entered is never settled here: only the original child's collection and
// publication can settle it.
func (c *Connector) Start(ctx context.Context, cmd StartCommand) (*StartResult, error) {
	if !c.slot(cmd.Slot) || ctx == nil || ctx.Err() != nil || !c.valid(cmd.OperationID) || !c.valid(cmd.CallID) || cmd.Select == nil {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if c.d.Reservations == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	generation, err := strconv.ParseUint(cmd.Slot.Publication().Generation, 10, 64)
	if err != nil || generation > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	callGeneration, err := strconv.ParseUint(cmd.Slot.Execution().Generation, 10, 64)
	if err != nil || callGeneration > 9007199254740991 {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	operation := cmd.OperationID
	attempt := newAttempt(cmd.Slot, generation, cmd.Audit)
	var owner *repo.RunToken
	if cmd.Run != nil {
		owner = cmd.Run.Owner
	}
	decision, err := c.d.Ledger.Admit(ctx, repo.LedgerAdmission[*Attempt]{OperationID: operation, Attempt: attempt, Owner: owner,
		Decide: func(held repo.LedgerHeld[*Attempt]) ledger.Refusal {
			owns := cmd.Run != nil && cmd.Run.Owns()
			// Scratch reserves its admission before its durable prepare. Do not
			// let a Shell start enter between that reservation and the native
			// staging lease.
			staging := cmd.Run != nil && !owns || held.ScratchPending() && !owns
			_, exists := held.Attempt(operation)
			// The ceiling stays until mutation-history retention (doc 39)
			// bounds the on-disk inventory.
			return ledger.AdmitConnectorProcess(*held.State(), staging, held.Entries(), exists, held.Len())
		}})
	switch {
	case decision == ledger.Staging:
		return nil, refuse("PROCESS_UNAVAILABLE")
	case decision != ledger.Admitted:
		return nil, uncertain()
	}
	finish := func(err error, beforeStart bool) {
		c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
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
	lease, err := cmd.Slot.Admit(ctx, authority.Shell)
	if err != nil {
		finish(err, true)
		return nil, err
	}
	// Copy original provenance once and pass the identical value to both owners.
	selected := ConnectorReservationScope{Host: cmd.Slot.Host(), OwnerID: c.d.OwnerID, ComputerID: c.d.ComputerID,
		CallID: cmd.CallID, ComputerGeneration: generation, Generation: callGeneration}
	c.d.Ledger.With(func(repo.LedgerHeld[*Attempt]) { attempt.origin = selected })
	reservation, err := c.d.Reservations.ConnectorProcessReservation(selected)
	if err != nil || reservation == nil {
		err = refuse("PROCESS_UNAVAILABLE")
		finish(err, true)
		return nil, err
	}
	prepared, workspace, err := cmd.Select(ctx, lease)
	if err != nil || prepared == nil || workspace == nil {
		err = Preparation(err)
		finish(err, true)
		return nil, err
	}
	service, err := NewForConnector(operation, selected, lease, prepared, reservation, c.d.Gate(), c.d.Clock)
	if err != nil {
		finish(err, true)
		return nil, err
	}
	blocked := false
	c.d.Ledger.With(func(held repo.LedgerHeld[*Attempt]) {
		attempt.service, attempt.workspace = service, workspace
		// A concurrent retirement that saw pending has already permanently
		// refused. A freeze already visible after selection also prevents
		// entering Dispatch.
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
	// The original child remains owned even when final Dispatch disclosure
	// fails. Its backend-lifetime collector never renews execution or READ.
	go c.collect(attempt, service, operation)
	if err != nil {
		return nil, err
	}
	return &StartResult{Response: out}, nil
}

// ShellCommand starts one connector shell command on the live slot. It is
// the owner-bound path for connector commands; a foreground self-test check
// reuses it without manufacturing a task, lease, producer or replacement.
type ShellCommand struct {
	Slot                capability.Slot
	OperationID, CallID string
	Input               client.ShellInput
	Select              capability.ShellSelection
	// Confirm confirms the request's execution still names this live slot.
	Confirm func(context.Context) error
	Run     *Run
}

// ShellResult is the started original shell command.
type ShellResult struct{ Response *DispatchResult }

// Dispatched is the shell start's acknowledgement; an absent result has none.
func (r *ShellResult) Dispatched() *DispatchResult {
	if r == nil {
		return nil
	}
	return r.Response
}

// Shell checks the shell input, confirms the slot, projects the audit
// command and starts the selected launch whose seal matches the input.
func (c *Connector) Shell(ctx context.Context, cmd ShellCommand) (*ShellResult, error) {
	in := cmd.Input
	if ctx == nil || cmd.Select == nil || !authority.RelativeCwd(in.RelativeCwd) || strings.ContainsRune(in.Command, 0) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if cmd.Run != nil && (in.WorkspaceID != cmd.Run.Workspace || in.RelativeCwd != "." || in.Write) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if cmd.Confirm == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	if err := cmd.Confirm(ctx); err != nil {
		return nil, err
	}
	// Only the filtered command enters the ledger.
	command := c.filter(ctx, in.Command)
	out, err := c.Start(ctx, StartCommand{Slot: cmd.Slot, OperationID: cmd.OperationID, CallID: cmd.CallID, Audit: command, Run: cmd.Run,
		Select: func(ctx context.Context, lease Execution) (Prepared, ObservationWorkspace, error) {
			prepared, workspace, err := cmd.Select(ctx, lease, in)
			if err != nil || prepared == nil || workspace == nil {
				return nil, nil, Preparation(err)
			}
			seal := prepared.Seal()
			cwd := seal.Root
			if in.RelativeCwd != "." {
				cwd += "/" + in.RelativeCwd
			}
			if seal.WorkspaceID != in.WorkspaceID || seal.Cwd != cwd || seal.Write != in.Write {
				return nil, nil, refuse("PROCESS_PREPARATION_SCOPE_REFUSED")
			}
			return prepared, workspace, nil
		}})
	if err != nil {
		return nil, err
	}
	if out == nil || out.Response == nil || out.Response.OperationID != cmd.OperationID || !c.valid(out.Response.Handle) {
		return nil, uncertain()
	}
	return &ShellResult{Response: out.Response}, nil
}

// filter filters the audit command. Audit is best effort: a slow filter
// must not hold a process start or Quit. Worker capacity is shared with
// terminal projection and stays bounded even if a filter never returns.
func (c *Connector) filter(ctx context.Context, value string) AuditCommand {
	filter := c.d.Filter
	if filter == nil {
		return ProjectAuditCommand(value, nil)
	}
	select {
	case c.d.Slots <- struct{}{}:
	default:
		return AuditCommand{}
	}
	done := make(chan AuditCommand, 1)
	go func() {
		defer func() { <-c.d.Slots }()
		done <- ProjectAuditCommand(value, filter)
	}()
	timer, stop := c.d.Timers.Timer(100 * time.Millisecond)
	defer stop()
	select {
	case command := <-done:
		return command
	case <-ctx.Done():
		return AuditCommand{}
	case <-timer:
		return AuditCommand{}
	}
}

// Preparation classifies a refused preparation. It never discloses an
// underlying message, command, path or source: only these closed facts cross
// the selection wrappers. Uncertain outcomes stay uncertain, and no
// classification grants permission to retry. Classifying twice changes
// nothing.
func Preparation(err error) error {
	code, unsure := "PROCESS_PREPARATION_UNAVAILABLE", false
	var reason NativeRefusalReason
	var service *Failure
	var denied *authority.Failure
	var native *NativeFailure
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
	return &Failure{Code: code, Unknown: unsure, NativeRefusalReason: reason}
}
