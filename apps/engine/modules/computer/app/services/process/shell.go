package process

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder/command"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellCommand starts one connector shell command. It is the owner-bound path
// for connector commands; a foreground self-test check reuses it without
// manufacturing a task, lease, producer or replacement.
type ShellCommand struct {
	OperationID, CallID string
	Input               process.ShellInput
	Full                bool
}

// ShellResult is the started original shell command.
type ShellResult struct{ Response *DispatchResult }

// Shell checks the shell input, confirms the slot, projects the audit
// command and starts the selected launch whose seal matches the input.
func (r ShellRunner) Shell(ctx context.Context, cmd ShellCommand) (*ShellResult, error) {
	on := r.on
	c := on.c
	if on.slot != nil && cmd.Full != (on.slot.Commands() == authority.FullCommands) {
		return nil, refuse("PROCESS_ACCESS_MISMATCH")
	}
	if ctx == nil || on.slot == nil || on.selected == nil {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	request, ok := command.New(cmd.Input, cmd.Full)
	if !ok || r.run != nil && !request.Scratch(r.run.Workspace) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if r.confirm == nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	if err := r.confirm(ctx); err != nil {
		return nil, err
	}
	in := request.Input()
	// Full commands can print the entire login environment. Keep only the mode.
	var audit AuditCommand
	if !cmd.Full {
		audit = c.filter(ctx, in.Command)
	}
	choose := func(ctx context.Context, lease Execution) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := on.selected(ctx, lease, in)
		if err != nil || prepared == nil || workspace == nil && !prepared.Seal().Full {
			return nil, nil, Preparation(err)
		}
		if !request.Matches(prepared.Seal()) {
			return nil, nil, refuse("PROCESS_PREPARATION_SCOPE_REFUSED")
		}
		return prepared, workspace, nil
	}
	out, err := on.ForStart(choose, r.run).Start(ctx, StartCommand{
		KeepStdinOpen: in.KeepStdinOpen, OperationID: cmd.OperationID, CallID: cmd.CallID, Audit: audit,
	})
	if err != nil {
		return nil, err
	}
	if out == nil || out.Response == nil || out.Response.OperationID != cmd.OperationID || !c.valid(out.Response.Handle) {
		return nil, uncertain()
	}
	return &ShellResult{Response: out.Response}, nil
}

// ShellRunner binds the confirmation of one execution and its optional scratch run.
type ShellRunner struct {
	on      Slotted
	confirm func(context.Context) error
	run     *Run
}

func (on Slotted) ForShell(confirm func(context.Context) error, run *Run) ShellRunner {
	return ShellRunner{on: on, confirm: confirm, run: run}
}

// Dispatched is the shell start's acknowledgement; an absent result has none.
func (r *ShellResult) Dispatched() *DispatchResult {
	if r == nil {
		return nil
	}
	return r.Response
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
