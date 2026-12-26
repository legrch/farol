package slot

import (
	"bytes"
	"context"
	"io"
	"os"
	"syscall"
	"time"

	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/netgex/command"
)

// Placement borrows the supervisor's pinned operation directory until return.
type Placement struct {
	BuildID string
	Place   func(context.Context, *os.File, string, string, []byte) error
}

// NewPlacement consumes one extraction name and the exact slot binding on fd3.
// An unconfirmed effect is never retried, including after a lost final reply.
func NewPlacement(d Placement) command.Command {
	return command.Command{Name: "place-verified-update", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 4 || args[0] != "--build-id" || args[1] != d.BuildID || !identity(d.BuildID) || args[2] != "--ready-sha256" || !identity(args[3]) || d.Place == nil {
			_, _ = io.WriteString(diagnostics, "UPDATE_PLACEMENT_INPUT_INVALID\n")
			return 2
		}
		directory := os.NewFile(directoryDescriptor, "operation")
		if directory == nil {
			return 75
		}
		syscall.CloseOnExec(directoryDescriptor)
		deadline := time.Now().Add(10 * time.Minute)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		data, err := pipe.ReadPipe(inputDescriptor, "verified-update", time.Now().Add(budget), maximum)
		name, binding, ok := bytes.Cut(data, []byte{'\n'})
		confirmed := err == nil && ok && d.Place(ctx, directory, string(name), args[3], binding) == nil
		if directory.Close() != nil || !confirmed || ctx.Err() != nil {
			return 75
		}
		const reply = "UPDATE_PLACED\n"
		if n, err := io.WriteString(out, reply); err != nil || n != len(reply) {
			return 75
		}
		return 0
	}}
}
