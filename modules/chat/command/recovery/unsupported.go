//go:build !darwin && !linux

package recovery

import (
	"io"

	"github.com/legrch/farol/pkg/command"
)

// InspectPreparedName is the exact first argument of the prepared inspection.
const InspectPreparedName = "inspect-prepared-empty-recovery"

// NewInspectPrepared returns the prepared inspection, which off Darwin and Linux exits 2
// without IO.
func NewInspectPrepared(d Dependencies) command.Command {
	return command.Command{Name: InspectPreparedName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunInspectPrepared(d, args, in, out, diagnostics)
	}}
}

// RunInspectPrepared exits 2 without IO: a prepared recovery is inspected on
// Darwin, and on Linux as a test target.
func RunInspectPrepared(Dependencies, []string, io.Reader, io.Writer, io.Writer) int { return 2 }
