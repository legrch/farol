// Package inspection records the terminal observation of a child process.
package inspection

import (
	"context"
	"time"

	inspectionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/pipe"
)

// Record binds the host reply for one terminal observation.
type Record func(context.Context, inspectionsvc.RecordTerminalCommand, func(recovery.Acknowledgement) error) error

type terminalRecords interface {
	RecordTerminal(context.Context, inspectionsvc.RecordTerminalCommand) error
}

// Each invocation owns the reply channel until the host confirms that reply.
func Bind[T terminalRecords](d *Deps, bind func(func(recovery.Acknowledgement) error) T) {
	d.Record = func(ctx context.Context, cmd inspectionsvc.RecordTerminalCommand, acknowledge func(recovery.Acknowledgement) error) error {
		return bind(acknowledge).RecordTerminal(ctx, cmd)
	}
}

// Confirmation is the claimed channel on which the host confirms the terminal
// record's reply. Read returns every byte of it to end of file by the deadline
// and releases it; Close releases it unread and does nothing after Read.
type Confirmation interface {
	Read(deadline time.Time, maximum int64) ([]byte, error)
	Close() error
}

// Deps are what the command needs from its caller.
type Deps struct {
	Record Record
	// Confirmation claims the terminal record's inherited confirmation
	// channel; nil claims descriptor 3, which --receipt-fd names.
	Confirmation func() (Confirmation, error)
	// Now starts the command's deadline.
	Now func() time.Time
}

// deadline is the command's context, started at the moment it always has.
func (d Deps) deadline(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.Background(), d.Now().Add(timeout))
}

// confirmation claims the channel before the command opens anything else.
func (d Deps) confirmation() (Confirmation, error) {
	if d.Confirmation != nil {
		return d.Confirmation()
	}
	held, err := pipe.Claim(receiptDescriptor, "farol-terminal-receipt")
	if err != nil {
		return nil, err
	}
	return held, nil
}
