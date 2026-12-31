package process

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder/command"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellCommand starts one connector shell command. It is the owner-bound path
// for connector commands.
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
	if !ok {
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
	var audit output.CommandExcerpt
	if !cmd.Full {
		audit = c.filter(ctx, in.Command)
	}
	choose := func(ctx context.Context, lease capability.Execution) (client.Prepared, client.ObservationWorkspace, error) {
		prepared, workspace, err := on.selected(ctx, lease, in)
		if err != nil || prepared == nil || workspace == nil && !prepared.Seal().Full {
			return nil, nil, process.Preparation(err)
		}
		if !request.Matches(prepared.Seal()) {
			return nil, nil, refuse("PROCESS_PREPARATION_SCOPE_REFUSED")
		}
		return prepared, workspace, nil
	}
	out, err := on.ForStart(choose).Start(ctx, StartCommand{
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

// ShellRunner binds the confirmation of one execution.
type ShellRunner struct {
	on      Slotted
	confirm func(context.Context) error
}

func (on Slotted) ForShell(confirm func(context.Context) error) ShellRunner {
	return ShellRunner{on: on, confirm: confirm}
}

// filter filters the audit command. Audit is best effort: a slow filter
// must not hold a process start or Quit. Worker capacity is shared with
// terminal projection and stays bounded even if a filter never returns.
func (c *Connector) filter(ctx context.Context, value string) output.CommandExcerpt {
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
