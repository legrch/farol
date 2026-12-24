// Package launcher is the inbound adapter of the run-desktop-launcher command.
// It hands the real standard streams to the desktop launcher unchanged and
// returns the launcher's exit code as it is.
package launcher

import (
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	desktopapp "github.com/legrch/farol/apps/engine/modules/release/app/services/desktop"
	"github.com/legrch/farol/pkg/command"
	"io"
	"os"
)

// Name is the exact first argument that selects the command.
const Name = "run-desktop-launcher"

// Launch runs the desktop launcher with the executable, the command's own
// arguments, the two real standard streams, the diagnostics writer and the
// policy that accepts a lifetime binding. It has the signature of the native
// desktop launcher's Run.
type Launch func(executable string, args []string, input, output *os.File, diagnostics io.Writer, validate func(client.DesktopLifetimeBinding, int, int64) bool) int

// Dependencies are what the command needs from its caller.
type Dependencies struct {
	// Executable reports the path of the running executable.
	Executable func() (string, error)
	// Launch runs the desktop launcher.
	Launch Launch
}

// New returns the run-desktop-launcher command. It exits 78 without any output
// when the executable is unknown or either stream is not an *os.File; otherwise
// it calls Launch with the same files, the arguments themselves and
// desktopapp.Valid, and returns its code unchanged.
func New(dependencies Dependencies) command.Command {
	return command.Command{Name: Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		executable, err := dependencies.Executable()
		input, inputOK := in.(*os.File)
		output, outputOK := out.(*os.File)
		if err != nil || !inputOK || !outputOK {
			return 78
		}
		return dependencies.Launch(executable, args, input, output, diagnostics, desktopapp.Valid)
	}}
}
