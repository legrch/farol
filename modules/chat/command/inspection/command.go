// Package inspection is the inbound adapter of Chat's native inspection and
// terminal-record commands. It parses each command's flags and input, runs one
// Chat inspection operation under the command's deadline, and maps the
// outcome to the command's bytes and exit code.
package inspection

import (
	"context"
	"strconv"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/inspection"
)

// State runs one native state inspection; it has the signature of
// inspection.Service.State.
type State func(context.Context, inspection.StateQuery) (*inspection.StateResult, error)

// Terminated runs one terminated-profile inspection; it has the signature of
// inspection.Service.Terminated.
type Terminated func(context.Context, inspection.TerminatedQuery) (*inspection.TerminatedResult, error)

// Record records one terminal observation; it has the signature of
// inspection.Service.Record.
type Record func(context.Context, inspection.RecordCommand) (*inspection.RecordResult, error)

// Dependencies are what the commands need from their caller.
type Dependencies struct {
	State      State
	Terminated Terminated
	Record     Record
	// Admissible is the terminated selection rule the service applies again;
	// the command refuses an inadmissible selection as invalid input.
	Admissible func(port.TerminatedProfileInput) bool
	// BuildID is the running build: --expected-build must name it, and the
	// output lines carry it.
	BuildID string
	// Now starts each command's deadline.
	Now func() time.Time
}

// root is one physical identity as canonical decimal strings.
type root struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

func physical(device, inode uint64) root {
	return root{strconv.FormatUint(device, 10), strconv.FormatUint(inode, 10)}
}

// deadline is the command's context, started at the moment it always has.
func (d Dependencies) deadline(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.Background(), d.Now().Add(timeout))
}

// late reports whether now has reached the command's deadline. The context's
// own timer may not have fired yet, so the clock is read directly; every
// ctx.Err() check before output and the check after the write use it.
func late(ctx context.Context, now func() time.Time) bool {
	deadline, ok := ctx.Deadline()
	return ok && !now().Before(deadline)
}
