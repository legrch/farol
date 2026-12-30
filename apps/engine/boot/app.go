package boot

import (
	"io"

	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	"github.com/legrch/netgex/command"
)

// BuildID is set by the build via -ldflags; it cannot be overridden by a client.
var BuildID = "development"

// App is the engine as one start of it takes its arguments. The zero App knows no
// command, and it owns nothing.
type App struct{ commands command.Table }

// New builds the application: it registers every command and builds no graph.
func New() (*App, error) {
	commands, err := commandTable()
	if err != nil {
		return nil, err
	}
	return &App{commands}, nil
}

// Run dispatches the exact first argument to its command; diagnostics never use
// stdout. Anything else answers with the usage line and writes nothing to
// stdout.
func (a *App) Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	return launchcommand.Dispatch(a.commands, args, in, out, diagnostics)
}
