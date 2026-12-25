// Command route-turn is a controlled test peer, never an application entry. It
// serves the real chat.route and task.registry methods over the real services,
// files and lease, with the turn service composed and closed by the functions
// boot composes and closes it with, so that the desktop's bridge can be held to
// them where `farol serve` cannot start: its native profile is macOS only. The
// settings document and the operations log are served beside them over their
// real files, the document without an approval, a native host or a model policy.
// No window, provider or installed profile is opened.
//
// ROUTE_TURN_EXPIRY_MS makes every turn's lifetime pass after that long.
// ROUTE_TURN_FAULTS names a folder that fails the saves of the live tasks: while
// it has a file "hold" a save waits, and with a file "unconfirmed" a save is made
// and cannot be confirmed. While it has a file named as a method of the settings
// document or of the operations log, a request for that method waits.
// ROUTE_TURN_RECEIVED names a new file that takes every byte this process reads
// from its pipe, as it reads it.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	chatclient "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	chatclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clock"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	auditdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/audit"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	desktopadapter "github.com/legrch/farol/apps/engine/modules/task/desktop/registry"
	stored "github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	repository "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
)

const fixtureBuild = "route-turn-cpu"

// hurried rings a lifetime's alarm after delay, and its time has then passed
// what the alarm was set for.
type hurried struct {
	chatclock.System
	delay time.Duration
	mu    sync.Mutex
	ahead time.Duration
}

func (h *hurried) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.System.Now().Add(h.ahead)
}

func (h *hurried) After(d time.Duration, run func()) chatclient.Alarm {
	return time.AfterFunc(h.delay, func() {
		h.mu.Lock()
		h.ahead += d
		h.mu.Unlock()
		run()
	})
}

func turnClock(expiry string) chatclient.Clock {
	millis, err := strconv.Atoi(expiry)
	if err != nil || millis < 1 {
		return chatclock.System{}
	}
	return &hurried{delay: time.Duration(millis) * time.Millisecond}
}

// has is whether the folder of faults has a file of that name.
func has(folder, name string) bool {
	_, err := os.Stat(filepath.Join(folder, name))
	return folder != "" && err == nil
}

// faults is the live tasks' repository whose saves the folder can fail.
type faults struct {
	taskrepo.Registry
	folder string
}

func (f faults) Own(ctx context.Context) (taskrepo.Owned, bool, error) {
	owned, busy, err := f.Registry.Own(ctx)
	if owned == nil {
		return owned, busy, err
	}
	return faulty{owned, f.folder}, busy, err
}

type faulty struct {
	taskrepo.Owned
	folder string
}

func (f faulty) Save(ctx context.Context, state stored.Stored, at time.Time, hold taskrepo.Hold) error {
	for has(f.folder, "hold") {
		time.Sleep(10 * time.Millisecond)
	}
	err := f.Owned.Save(ctx, state, at, hold)
	if err == nil && has(f.folder, "unconfirmed") {
		return taskrepo.ErrRegistryUnknown
	}
	return err
}

func (f faulty) Confirm(ctx context.Context, next stored.Stored, previous *stored.Stored) error {
	if has(f.folder, "unconfirmed") {
		return taskrepo.ErrRegistryUnknown
	}
	return f.Owned.Confirm(ctx, next, previous)
}

// alone is every owner around the settings document in a process that has none.
type alone struct{}

func (alone) Withdraw(context.Context) (peer.DocumentPublisher, error) { return alone{}, nil }
func (alone) Hold(context.Context) error                               { return nil }
func (alone) Publish(context.Context, *document.Object) error          { return nil }
func (alone) Behind() bool                                             { return false }
func (alone) Amend(context.Context, *document.Object) error            { return nil }
func (alone) Served() peer.Served                                      { return peer.Served{Kind: peer.ServedNone} }
func (alone) Changed(context.Context, *document.Object, *document.Object) (bool, error) {
	return false, nil
}
func (alone) Ready(context.Context, uint64, any) bool { return true }

// Approved says that nothing was ever approved: a missing file is a first run.
func (alone) Approved(context.Context) (bool, error) { return false, nil }

// settingsDocument is the settings document of a state directory under its one
// writer. computer names the computer of a first run.
func settingsDocument(ctx context.Context, directory, computer string) (map[string]envelope.Method, error) {
	file, err := settingsrepo.Open(directory)
	if err != nil {
		return nil, err
	}
	writer := settingssvc.New(settingssvc.Dependencies{Documents: file, History: alone{}, Tasks: alone{}, Models: alone{},
		NewID: func() string { return computer }, WithTimeout: context.WithTimeout})
	if _, err := writer.Attach(ctx, settingssvc.AttachCommand{Authority: alone{}}); err != nil {
		return nil, err
	}
	if _, err := writer.Initialize(ctx, settingssvc.InitializeCommand{}); err != nil {
		return nil, err
	}
	return policydesktop.Document{Owner: writer, Claim: policydesktop.Lifetime()}.Methods(), nil
}

// operationsLog is the operations log of a state directory. No process runs
// here whose end it could read.
func operationsLog(ctx context.Context, directory, generation string) auditdesktop.Log {
	ends := func(context.Context, string, string, string) *wire.ComputerProcessTerminalAudit { return nil }
	served := auditsvc.New(auditsvc.Dependencies{Ends: auditdesktop.Ends(ends), Clock: accessrepo.Clock{}, Limits: audit.Kept,
		Generation: generation, Gate: &sync.Mutex{}, Repository: auditrepo.New(filepath.Join(directory, "operations"), audit.Kept, time.Now)})
	return auditdesktop.New(served, auditdesktop.Run(ctx, served))
}

// held keeps a request waiting while the folder names its method, or until the
// process ends.
func held(methods map[string]envelope.Method, folder string) map[string]envelope.Method {
	for name, method := range methods {
		handle := method.Handle
		method.Handle = func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			for has(folder, name) && ctx.Err() == nil {
				time.Sleep(10 * time.Millisecond)
			}
			return handle(ctx, request)
		}
		methods[name] = method
	}
	return methods
}

// compose is the server and the one step that closes what it serves. Without a
// state directory nothing has a file, as in `farol serve`.
func compose(ctx context.Context, profile, directory string, set settings, diagnostic io.Writer) (*desktopserver.Server, lifetime.Step, error) {
	parts := owner.Dependencies{Clock: clock.System{}, IDs: id.Random{}, Log: log.New(diagnostic, "", 0), Gate: &sync.Mutex{}}
	state := func(build func(string) error) error {
		if directory == "" {
			return nil
		}
		return build(directory)
	}
	err := state(func(directory string) (err error) {
		files, err := repository.New(filepath.Join(directory, "live-tasks"))
		if err != nil {
			return err
		}
		parts.Repository = faults{files, set.faults}
		parts.Lease, err = lease.NewAdmission(directory, fixtureBuild)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	// Every launch is its own backend lifetime, as in `farol serve`.
	generation, err := id.Random{}.New()
	if err != nil {
		return nil, nil, err
	}
	tasks := owner.New(parts)
	turns, err := container.Turns(state, tasks, turnClock(set.expiry))
	if err != nil {
		return nil, nil, err
	}
	closing := container.CloseTasks(turns, tasks)
	var documents, logged map[string]envelope.Method
	err = state(func(directory string) (err error) {
		documents, err = settingsDocument(ctx, directory, generation)
		if err != nil {
			return err
		}
		operations := operationsLog(ctx, directory, generation)
		logged = operations.Host()
		closeTasks := closing
		closing = func() error {
			defer operations.Close()
			return closeTasks()
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	methods, err := envelope.Merge(desktopadapter.Methods(tasks), turns.Methods(), held(documents, set.faults), held(logged, set.faults))
	if err != nil {
		return nil, nil, err
	}
	server, err := desktopserver.New(desktopserver.Config{BuildID: fixtureBuild, ProfileID: profile, Generation: generation, Methods: methods})
	if err != nil {
		return nil, nil, err
	}
	return server, closing, nil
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

// settings are what a test asks of the fixture.
type settings struct{ expiry, faults, received string }

// recorded is the pipe with a copy of what is read from it.
type recorded struct {
	io.Reader
	io.Closer
}

func record(in io.ReadCloser, name string) (io.ReadCloser, error) {
	if name == "" {
		return in, nil
	}
	file, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return recorded{io.TeeReader(in, file), in}, nil
}

func run(args []string, set settings, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	in, err := record(in, set.received)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_record_failed")
		return 2
	}
	server, closing, err := compose(ctx, option(args, "--profile"), option(args, "--state-directory"), set, diagnostic)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	err = server.Serve(ctx, in, out)
	if closeErr := closing(); err != nil || closeErr != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() {
	set := settings{expiry: os.Getenv("ROUTE_TURN_EXPIRY_MS"), faults: os.Getenv("ROUTE_TURN_FAULTS"), received: os.Getenv("ROUTE_TURN_RECEIVED")}
	os.Exit(run(os.Args[1:], set, os.Stdin, os.Stdout, os.Stderr))
}
