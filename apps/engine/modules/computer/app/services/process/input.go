package process

import (
	"context"
	"unicode/utf8"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

type InputCommand struct {
	OperationID      string
	Handle           string
	InputOperationID string
	Sequence         uint32
	Text             string
	Close            bool
}

type InputResult struct {
	NextSequence uint32
}

// Input consumes a sequence even if the answer later gets lost. An uncertain
// write permanently fences the pipe without preventing output reads or Stop.
func (on Slotted) Input(ctx context.Context, cmd InputCommand) (*InputResult, error) {
	c := on.c
	if !c.slot(on.slot) || !c.valid(cmd.OperationID) || !c.valid(cmd.Handle) || !c.valid(cmd.InputOperationID) || cmd.InputOperationID == cmd.OperationID ||
		cmd.Sequence == ^uint32(0) || len(cmd.Text) > process.WindowBytes || !utf8.ValidString(cmd.Text) || cmd.Text == "" && !cmd.Close {
		return nil, refuse("PROCESS_INPUT_INVALID")
	}
	write, err := c.d.Commands.Write(capabilityport.CommandWrite{
		OperationID:  cmd.OperationID,
		Handle:       cmd.Handle,
		ConnectionID: on.slot.ConnectionID(),
		Sequence:     cmd.Sequence,
	})
	if err != nil {
		return nil, err
	}
	sent, known := false, false
	defer func() {
		write.End(capabilityport.CommandEndParams{
			Sent:   sent,
			Known:  known,
			Closed: cmd.Close,
		})
	}()
	if err := on.fullAccess(ctx, nil); err != nil {
		return nil, err
	}
	if err := c.d.Claim.Consume(cmd.InputOperationID); err != nil {
		return nil, uncertain()
	}
	child, err := write.Input(ctx, cmd.Handle)
	if err != nil {
		return nil, err
	}
	if ctx.Err() != nil || current(ctx, on.slot, refuse("PROCESS_UNAVAILABLE")) != nil {
		return nil, refuse("PROCESS_UNAVAILABLE")
	}
	sent = true
	if child.Input(ctx, cmd.Text, cmd.Close) != nil || current(ctx, on.slot, uncertain()) != nil || ctx.Err() != nil {
		return nil, uncertain()
	}
	known = true
	return &InputResult{NextSequence: cmd.Sequence + 1}, nil
}
