package container_test

import (
	"io"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
)

// Some tests of this package drive the command line, or a child process's whole
// one, over state only the package can build. boot imports the package, so only
// this external half of the test binary can reach boot.Run.
func init() {
	container.Run = func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		// Written only on a change, so parallel commands of one test do not race.
		if boot.BuildID != container.BuildID {
			boot.BuildID = container.BuildID
		}
		return boot.Run(args, in, out, diagnostics)
	}
}
