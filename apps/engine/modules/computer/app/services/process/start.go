package process

import (
	"context"
	"strconv"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// StartProcessCommand starts one connector shell command. It is the owner-bound path
// for connector commands: requests cannot inject a slot, lease, scope, journal
// or replacement producer.
type StartProcessCommand struct {
	OperationID string
	CallID      string
	Input       process.ShellInput
	Full        bool
}

// StartProcessResult is the started original child.
type StartProcessResult struct {
	Handle string
}

// StartProcess checks the shell input, confirms the slot, projects the audit command
// and starts the selected launch whose seal matches the input.
//
// It joins the current connector, its execution route, the shared
// operation ledger and the durable reservation before ONE selected Dispatch.
// The ledger admits the attempt and the root's claim set claims its ID; any
// later error keeps that attempt consumed, and an error after Dispatch was
// entered is never settled here: only the original child's collection and
// publication can settle it.
func (s starter) StartProcess(ctx context.Context, cmd StartProcessCommand) (*StartProcessResult, error) {
	on := s.on
	c := on.c
	if on.slot != nil && cmd.Full != (on.slot.Commands() == authority.FullCommands) {
		return nil, refuse("PROCESS_ACCESS_MISMATCH")
	}
	if ctx == nil || on.slot == nil || on.selected == nil {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	request, ok := process.New(cmd.Input, cmd.Full)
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
	audit := c.filter(ctx, in.Command)
	local := on.slot.Host().Client == identity.ClaudeLocal
	var shown string
	if local {
		shown = audit.Line()
	}
	if cmd.Full {
		// Only the owner sees the projected line. Full audit carries no command.
		shown, audit = audit.Line(), output.CommandExcerpt{}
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
	started, err := c.d.Commands.Begin(ctx, capabilityport.CommandAttempt{
		OperationID: operation,
		Participant: execution.ParticipantID,
		Generation:  generation,
		Full:        full,
		Owner:       on.slot,
		Excerpt:     audit,
		Shown:       shown,
		End:         endStart,
	})
	if err != nil {
		return nil, err
	}
	lease, err := on.slot.Admit(ctx, authority.Shell)
	if err != nil {
		started.Refuse(err)
		return nil, err
	}
	if lease == nil || lease.Binding().ParticipantID != execution.ParticipantID {
		err = refuse("AUTHORITY_TASK_MISMATCH")
		started.Refuse(err)
		return nil, err
	}
	// Copy original provenance once and pass the identical value to both owners.
	host := c.d.Identity.Identity()
	selected := process.ConnectorScope{
		ConnectionID:       on.slot.ConnectionID(),
		Host:               on.slot.Host(),
		OwnerID:            host.OwnerID,
		ComputerID:         host.ComputerID,
		CallID:             cmd.CallID,
		ComputerGeneration: generation,
		Generation:         callGeneration,
	}
	reservation, err := started.Originate(selected)
	if err != nil {
		return nil, err
	}
	in.Client = selected.Host.Client
	selection, err := on.selected.Select(ctx, capabilityport.SelectShellParams{
		Execution: lease,
		Input:     in,
	})
	var launch capabilityport.SelectShellResult
	if selection != nil {
		launch = *selection
	}
	prepared, workspace := launch.Prepared, launch.Workspace
	switch {
	case err != nil || prepared == nil || workspace == nil && !prepared.Seal().Full:
	case !request.Matches(prepared.Seal()):
		err = refuse("PROCESS_PREPARATION_SCOPE_REFUSED")
	}
	if err != nil || prepared == nil || prepared.Seal().Full != full || workspace == nil && !full {
		err = process.Preparation(err, context.DeadlineExceeded, context.Canceled)
		started.Refuse(err)
		return nil, err
	}
	var background capabilityport.Execution
	if full {
		background = on.slot.Background(lease)
		if background == nil || background.Binding() != lease.Binding() || !background.Deadline().Equal(lease.Deadline()) {
			err = refuse("PROCESS_UNAVAILABLE")
			started.Refuse(err)
			return nil, err
		}
	}
	service, err := c.d.Engine.Open(capabilityport.ProcessStart{
		OperationID:  operation,
		Scope:        selected,
		Lease:        lease,
		Background:   background,
		Prepared:     prepared,
		Reservations: reservation,
	})
	if err != nil {
		started.Refuse(err)
		return nil, err
	}
	run := capabilityport.RunParams{
		Process:   service,
		Workspace: workspace,
		KeepOpen:  in.KeepStdinOpen,
	}
	if full || local {
		run.Folder = prepared.Seal().Cwd
	}
	handle, err := started.Run(ctx, run)
	if err != nil {
		return nil, err
	}
	if !c.valid(handle) {
		return nil, uncertain()
	}
	return &StartProcessResult{Handle: handle}, nil
}

// starter binds the confirmation of one execution to the live slot and its
// shell.
type starter struct {
	on      Slotted
	confirm func(context.Context) error
}

// ForStart binds the confirmation of one execution.
func (on Slotted) ForStart(confirm func(context.Context) error) starter {
	return starter{
		on:      on,
		confirm: confirm,
	}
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
		done <- output.ProjectCommand(value, filter.Mask)
	}()
	timer, stop := c.d.Timers.Timer(100 * time.Millisecond)
	defer stop()
	select {
	case finished := <-done:
		return finished
	case <-ctx.Done():
		return output.CommandExcerpt{}
	case <-timer:
		return output.CommandExcerpt{}
	}
}
