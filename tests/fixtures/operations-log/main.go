// Command operations-log is a controlled test peer, never an application entry.
// It serves the real operations log methods over the real capabilities and files,
// composed as boot composes them, so that the desktop's store and window reader
// can be held to them where `farol serve` cannot start: its native profile is
// macOS only. No window, provider or installed profile is opened.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	desktopserver "github.com/legrch/farol/pkg/server"
)

const fixtureBuild = "operations-log-cpu"

// fixtureProfile is the profile the handshake names.
const fixtureProfile = "profile"

func compose(directory string) (*desktopserver.Server, error) {
	if !filepath.IsAbs(directory) {
		return nil, fmt.Errorf("state directory")
	}
	// Every run is a backend of its own.
	generation, err := envelope.NewID()
	if err != nil {
		return nil, err
	}
	log := auditcap.New(auditcap.Deps{
		Repository: auditrepo.New(auditrepo.Folder(directory), audit.Kept, time.Now),
		Ends:       unread{},
		Clock:      clock.System{},
		Limits:     audit.Kept,
		Generation: generation,
		Gate:       &sync.Mutex{},
	})
	// No process runs here whose end the background work could read: it ends at once.
	over, end := context.WithCancel(context.Background())
	end()
	served, err := auditrpc.Open(operationscap.New(over, operationscap.Deps{
		Log:    log,
		Timers: clock.System{},
		Gate:   &sync.Mutex{},
		Now:    time.Now,
	}))
	if err != nil {
		return nil, err
	}
	return desktopserver.New(desktopserver.Config{
		BuildID:    fixtureBuild,
		ProfileID:  fixtureProfile,
		Generation: generation,
		Methods:    served.Host(),
	})
}

// option is the value of one launch argument. The client passes the whole list
// of a native launch; the fixture takes only what it serves with.
func option(args []string, name string) string {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

func run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	server, err := compose(option(args, "--state-directory"))
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	if err := server.Serve(ctx, in, out); err != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

// unread knows no process's end.
type unread struct{}

func (unread) ProcessEnd(context.Context, audit.Reference) *audit.Fact { return nil }
