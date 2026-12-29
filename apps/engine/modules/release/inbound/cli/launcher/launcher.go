// Package launcher is the inbound adapter of the run-desktop-launcher command.
// It hands the real standard streams to the desktop launcher unchanged and
// returns the launcher's exit code as it is.
package launcher

import (
	"io"
	"os"

	"github.com/legrch/netgex/command"
)

// Name is the exact first argument that selects the command.
const Name = "run-desktop-launcher"

// Launch runs the packaged desktop with the original streams.
type Launch func(executable string, args []string, input, output *os.File, diagnostics io.Writer) int

// Dependencies are what the command needs from its caller.
type Dependencies struct {
	// Executable reports the path of the running executable.
	Executable func() (string, error)
	// Launch runs the desktop launcher.
	Launch Launch
}

// New returns the run-desktop-launcher command. It exits 78 without any output
// when the executable is unknown or either stream is not an *os.File; otherwise
// it passes the arguments and files through and returns the exit code unchanged.
func New(dependencies Dependencies) command.Command {
	return command.Command{Name: Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		executable, err := dependencies.Executable()
		input, inputOK := in.(*os.File)
		output, outputOK := out.(*os.File)
		if err != nil || !inputOK || !outputOK {
			return 78
		}
		return dependencies.Launch(executable, args, input, output, diagnostics)
	}}
}
