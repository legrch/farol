// Package launcher is the inbound adapter of the run-desktop-launcher command.
// It hands the real standard streams to the desktop launcher unchanged and
// returns the launcher's exit code as it is.
package launcher

import (
	"context"
	"io"
	"os"

	"github.com/legrch/netgex/command"

	supervisesvc "github.com/legrch/farol/apps/engine/modules/release/app/services/supervise"
	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// Name is the exact first argument that selects the command.
const Name = "run-desktop-launcher"

// Launch runs the packaged desktop with the original streams.
type Launch func(executable string, args []string, input, output *os.File, diagnostics io.Writer, asked func()) update.Ended

// Deps are what the command needs from its caller.
type Deps struct {
	// Executable reports the path of the running executable.
	Executable func() (string, error)
	// Launch runs the desktop launcher.
	Launch      Launch
	Tell        func(update.Status)
	Supervision supervisesvc.Deps
	Loop        func(func() int) int
}

// New returns the run-desktop-launcher command. It exits 78 without any output
// when the executable is unknown or either stream is not an *os.File; otherwise
// it passes the arguments and files through and returns the exit code unchanged.
func New(dependencies Deps) command.Command {
	return command.Command{
		Name: Name,
		Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			executable, err := dependencies.Executable()
			input, inputOK := in.(*os.File)
			output, outputOK := out.(*os.File)
			if err != nil || !inputOK || !outputOK {
				return 78
			}
			run := func() int {
				deps := dependencies.Supervision
				deps.Desktop = packaged{
					tell: dependencies.Tell,
					start: func(asked func()) update.Ended {
						return dependencies.Launch(executable, args, input, output, diagnostics, asked)
					},
				}
				result, err := supervisesvc.New(deps).Run(context.Background(), supervisesvc.RunCommand{})
				if err != nil {
					return 78
				}
				return result.Code
			}
			if dependencies.Loop != nil {
				return dependencies.Loop(run)
			}
			return run()
		},
	}
}

type packaged struct {
	start func(func()) update.Ended
	tell  func(update.Status)
}

func (p packaged) Run(asked func()) update.Ended {
	return p.start(asked)
}

func (p packaged) Tell(status update.Status) {
	p.tell(status)
}
