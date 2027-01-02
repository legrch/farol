package launch

import (
	"fmt"
	"io"

	"github.com/legrch/netgex/command"
)

// usage answers every argument no command owns.
const usage = "usage: farol " + Name + " --state-directory <path> --owner <id> --home <path>, " + Name + " --check-settings <path>, or run --state-directory <path> [--home <path>]"

// Dispatch runs the command of the table that the exact first argument selects
// and returns its exit code. What no command owns, and everything where the
// table is the zero one, is answered with the usage line on diagnostics, nothing
// on stdout and exit 2.
func Dispatch(commands command.Table, args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	code, found := commands.Dispatch(args, in, out, diagnostics)
	if !found {
		fmt.Fprintln(diagnostics, usage)
		return 2
	}
	return code
}
