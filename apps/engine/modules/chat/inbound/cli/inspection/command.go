// Package inspection records the terminal observation of a child process.
package inspection

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/pipe"
)

// Record binds the host reply for one terminal observation.
type Record func(context.Context, inspection.RecordTerminalCommand, func(recovery.Acknowledgement) error) (*inspection.RecordTerminalResult, error)

// Bind installs the service that records the command and confirms its reply.
func (d *Dependencies) Bind(service *inspection.Service) {
	d.Record = func(ctx context.Context, cmd inspection.RecordTerminalCommand, acknowledge func(recovery.Acknowledgement) error) (*inspection.RecordTerminalResult, error) {
		return inspection.For(service, acknowledge).RecordTerminal(ctx, cmd)
	}
}

// Confirmation is the claimed channel on which the host confirms the terminal
// record's reply. Read returns every byte of it to end of file by the deadline
// and releases it; Close releases it unread and does nothing after Read.
type Confirmation interface {
	Read(deadline time.Time, maximum int64) ([]byte, error)
	Close() error
}

// Dependencies are what the command needs from its caller.
type Dependencies struct {
	Record Record
	// Confirmation claims the terminal record's inherited confirmation
	// channel; nil claims descriptor 3, which --receipt-fd names.
	Confirmation func() (Confirmation, error)
	// Now starts the command's deadline.
	Now func() time.Time
}

// deadline is the command's context, started at the moment it always has.
func (d Dependencies) deadline(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.Background(), d.Now().Add(timeout))
}

// confirmation claims the channel before the command opens anything else.
func (d Dependencies) confirmation() (Confirmation, error) {
	if d.Confirmation != nil {
		return d.Confirmation()
	}
	held, err := pipe.Claim(receiptDescriptor, "farol-terminal-receipt")
	if err != nil {
		return nil, err
	}
	return held, nil
}
