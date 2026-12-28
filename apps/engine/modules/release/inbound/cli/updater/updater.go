// Package updater is the inbound adapter of the run-closed-release-helper and
// run-live-release-helper commands. Each refuses any argument, makes exactly
// one Release updater attempt under the bound captured at process start, and
// maps its outcome, unchanged, to the terminal line and exit code.
package updater

import (
	"context"
	"io"
	"time"

	updaterapp "github.com/legrch/farol/apps/engine/modules/release/app/services/updater"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/netgex/command"
)

// The exact first arguments that select the commands. They are flat,
// kebab-case and verb-first like their siblings; the engine starts
// the live one for an update of the running app and the owned one for a
// replacement from outside it. Only tests start the closed one, with the
// promotion lease on fd5. None has an interpreter alternative.
const (
	ClosedName = "run-closed-release-helper"
	OwnedName  = "run-owned-release-helper"
	LiveName   = "run-live-release-helper"
)

// Closed runs the closed updater; it has the signature of
// updaterapp.Service.Closed.
type Closed func(context.Context, updaterapp.ClosedCommand) (*updaterapp.ClosedResult, error)

// Live runs the live updater; it has the signature of
// updaterapp.Service.Live.
type Live func(context.Context, updaterapp.LiveCommand) (*updaterapp.LiveResult, error)

// Dependencies are what the commands need from their caller.
type Dependencies struct {
	Closed Closed
	Live   Live
	// Now is the wall clock the original bound starts from.
	Now func() time.Time
}

// The exit codes of the Python helper's contract.
const (
	exitSucceeded = 0
	exitRefused   = 70
	exitUnknown   = 79
)

// NewClosed returns the run-closed-release-helper command.
func NewClosed(dependencies Dependencies) command.Command {
	return closedCommand(ClosedName, dependencies)
}

// OwnedDependencies are composed only with inherited installation custody.
type OwnedDependencies struct {
	Closed Closed
	Now    func() time.Time
}

// NewOwned has no fallback to standalone acquisition.
func NewOwned(d OwnedDependencies) command.Command {
	return closedCommand(OwnedName, Dependencies{Closed: d.Closed, Now: d.Now})
}

func closedCommand(name string, dependencies Dependencies) command.Command {
	return command.Command{Name: name, Run: run(name, dependencies.Now, func(ctx context.Context, until time.Time) (updaterdomain.Outcome, bool) {
		result, err := dependencies.Closed(ctx, updaterapp.ClosedCommand{Until: until})
		if err != nil || result == nil {
			return updaterdomain.Outcome{}, false
		}
		return result.Outcome, true
	})}
}

// NewLive returns the run-live-release-helper command.
func NewLive(dependencies Dependencies) command.Command {
	return command.Command{Name: LiveName, Run: run(LiveName, dependencies.Now, func(ctx context.Context, until time.Time) (updaterdomain.Outcome, bool) {
		result, err := dependencies.Live(ctx, updaterapp.LiveCommand{Until: until})
		if err != nil || result == nil {
			return updaterdomain.Outcome{}, false
		}
		return result.Outcome, true
	})}
}

// run is one command. The bound is captured first. Any argument is refused
// with the usage line and exit 2 before a descriptor is touched or stdout is
// written. The one attempt's outcome is written once as the terminal line,
// and its exit code is returned unchanged; a panic, or an attempt that
// reports no outcome, is unknown without an operation ID. Standard input is
// not used.
func run(name string, now func() time.Time, attempt func(context.Context, time.Time) (updaterdomain.Outcome, bool)) func([]string, io.ReadCloser, io.WriteCloser, io.Writer) int {
	return func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) (exit int) {
		until := now().Add(updaterdomain.EntryBudget)
		if len(args) != 0 {
			_, _ = io.WriteString(diagnostics, "usage: farol "+name+"\n")
			return 2
		}
		defer func() {
			if p := recover(); p != nil {
				line, code := settle(updaterdomain.Lost(""))
				write(out, line)
				exit = code
			}
		}()
		outcome, ok := attempt(context.Background(), until)
		if !ok {
			outcome = updaterdomain.Lost("")
		}
		line, code := settle(outcome)
		write(out, line)
		return code
	}
}

// settle maps an outcome to the Python helper's terminal line and exit code:
// json.dumps of a dict built in the order phase, [error], operationId, with
// ", " and ": " separators and one trailing newline. Every value was admitted
// by an ASCII-only pattern, so no escaping applies.
//
//	succeeded  {"phase": P, "operationId": ID}              exit 0
//	refused    {"phase": P, "error": C, "operationId": ID}  exit 70
//	unknown    {"phase": "unknown", "error": "internal"[, "operationId": ID]}  exit 79
func settle(o updaterdomain.Outcome) ([]byte, int) {
	line := `{"phase": "` + o.Phase + `"`
	if o.Code != "" {
		line += `, "error": "` + o.Code + `"`
	}
	if o.OperationID != "" {
		line += `, "operationId": "` + o.OperationID + `"`
	}
	line += "}\n"
	switch o.Kind {
	case updaterdomain.Succeeded:
		return []byte(line), exitSucceeded
	case updaterdomain.Refused:
		return []byte(line), exitRefused
	}
	return []byte(line), exitUnknown
}
