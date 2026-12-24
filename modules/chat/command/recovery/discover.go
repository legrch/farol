package recovery

import (
	"io"

	"github.com/legrch/farol/pkg/command"
)

// DiscoverName is the exact first argument of the preserved-profile
// discovery.
const DiscoverName = "discover-preserved-profile"

// NewDiscover returns the discover-preserved-profile command; see
// RunDiscover.
func NewDiscover(d Dependencies) command.Command {
	return command.Command{Name: DiscoverName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunDiscover(d, args, in, out, diagnostics)
	}}
}

// RunDiscover is the separate read-only entry that discovers the scope
// generation and digests a preparation must select; the observation keeps
// its own input contract. Both entries keep the same bounded codec, original
// budget, bytes and exit codes; see inspectPreserved.
func RunDiscover(d Dependencies, args []string, in io.Reader, out, diagnostics io.Writer) int {
	return inspectPreserved(d, args, in, out, diagnostics, true)
}
