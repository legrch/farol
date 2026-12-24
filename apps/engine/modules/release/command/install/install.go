// Package install is the inbound adapter of the run-install-release-swap
// command. It admits only the exact flags the installer script passes, runs
// one Release install swap under its deadline and maps the result to the
// command's bytes and exit code.
package install

import (
	"context"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"time"

	installapp "github.com/legrch/farol/apps/engine/modules/release/app/services/install"
	"github.com/legrch/farol/pkg/command"
)

// Name is the exact first argument that selects the command.
const Name = "run-install-release-swap"

// Swap runs one install swap; it has the signature of installapp.Service.Swap.
type Swap func(context.Context, installapp.SwapCommand) (*installapp.SwapResult, error)

// Dependencies are what the command needs from its caller.
type Dependencies struct {
	// WriteAhead writes the staged tree to the disk before the swap's limit
	// starts, giving up at until.
	WriteAhead func(staged string, until time.Time) error
	// Swap runs the install swap.
	Swap Swap
}

// New returns the run-install-release-swap command. Invalid input exits 2
// with INSTALL_INPUT_INVALID on diagnostics, after the flag package's own
// message for a parse error. A refused or unknown swap exits 1 with its error
// text. A completed swap exits 0 and writes its success line; that line is
// best effort, and a failed write does not change the exit code. Standard
// input is not used.
func New(dependencies Dependencies) command.Command {
	return command.Command{Name: Name, Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		f := flag.NewFlagSet(Name, flag.ContinueOnError)
		f.SetOutput(diagnostics)
		var cmd installapp.SwapCommand
		f.StringVar(&cmd.Staged, "staged-app", "", "private staged bundle")
		f.StringVar(&cmd.Manifest, "manifest", "", "verified release manifest")
		f.StringVar(&cmd.Installed, "installed", "", "canonical installation slot")
		f.StringVar(&cmd.Evidence, "evidence", "", "private attempt evidence")
		if f.Parse(args) != nil || f.NArg() != 0 || cmd.Installed != "/Applications/Farol.app" || cmd.Evidence == "" || cmd.Staged != filepath.Join(cmd.Evidence, "staged.app") || cmd.Manifest != filepath.Join(cmd.Evidence, "farol-release.json") {
			fmt.Fprintln(diagnostics, "INSTALL_INPUT_INVALID")
			return 2
		}
		// A tree copied moments ago can take most of the limit to reach the disk.
		if dependencies.WriteAhead(cmd.Staged, time.Now().Add(installapp.WriteAheadTimeout)) != nil {
			fmt.Fprintln(diagnostics, "INSTALL_SWAP_UNAVAILABLE")
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), installapp.Timeout)
		defer cancel()
		if _, err := dependencies.Swap(ctx, cmd); err != nil {
			fmt.Fprintln(diagnostics, err)
			return 1
		}
		_, _ = fmt.Fprintln(out, "Native installation placement completed")
		return 0
	}}
}
