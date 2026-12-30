package process

import (
	"context"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// ShellCommand starts one connector shell command. It is the owner-bound path
// for connector commands; a foreground self-test check reuses it without
// manufacturing a task, lease, producer or replacement.
type ShellCommand struct {
	OperationID, CallID string
	Input               process.ShellInput
	Full                bool
	// Confirm confirms the request's execution still names this live slot.
	Confirm func(context.Context) error
	Run     *Run
}

// ShellResult is the started original shell command.
type ShellResult struct{ Response *DispatchResult }

// Shell checks the shell input, confirms the slot, projects the audit
// command and starts the selected launch whose seal matches the input.
func (on Slotted) Shell(ctx context.Context, cmd ShellCommand) (*ShellResult, error) {
	c, in := on.c, cmd.Input
	if on.slot != nil && cmd.Full != (on.slot.Commands() == authority.FullCommands) {
		return nil, refuse("PROCESS_ACCESS_MISMATCH")
	}
	if ctx == nil || on.slot == nil || on.selected == nil || strings.ContainsRune(in.Command, 0) ||
		!authority.CommandCwd(in.RelativeCwd, cmd.Full) {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	if in.KeepStdinOpen && (!cmd.Full || in.Stdin != "") {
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
	full := cmd.Full
	// Full commands can print the entire login environment. Keep only the mode.
	var command AuditCommand
	if full {
		in.Write = true
	} else {
		command = c.filter(ctx, in.Command)
	}
	out, err := on.Start(ctx, StartCommand{KeepStdinOpen: in.KeepStdinOpen, OperationID: cmd.OperationID, CallID: cmd.CallID, Audit: command, Run: cmd.Run,
		Select: func(ctx context.Context, lease Execution) (Prepared, ObservationWorkspace, error) {
			prepared, workspace, err := on.selected(ctx, lease, in)
			if err != nil || prepared == nil || workspace == nil && !prepared.Seal().Full {
				return nil, nil, Preparation(err)
			}
			seal := prepared.Seal()
			cwd := seal.Root
			if in.RelativeCwd != "." {
				cwd += "/" + in.RelativeCwd
			}
			if seal.Full != full || seal.WorkspaceID != in.WorkspaceID || seal.Write != in.Write || !full && seal.Cwd != cwd {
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
