// Command task-registry is a controlled test peer, never an application entry. It
// serves the real task.registry methods over the real service, files and lease,
// so that the desktop's bridge can be held to them where `farol serve` cannot
// start: its native profile is macOS only. The settings document and the
// operations log are served beside them over their real files, the document
// without an approval, a native host or a model policy. No window, provider or
// installed profile is opened.
//
// TASK_REGISTRY_FAULTS names a folder: while it has a file "hold" a save of the
// live tasks waits, and while it has a file named as a method of the settings
// document or of the operations log, a request for that method waits.
// TASK_REGISTRY_RECEIVED names a new file that takes every byte this
// process reads from its pipe, as it reads it.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/tests/support/settingsfixture"

	"github.com/legrch/farol/apps/engine/boot/container"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	auditcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/audit"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/id"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
)

const fixtureBuild = "task-registry-peer"

// fixtureProfile is the profile the handshake names.
const fixtureProfile = "profile"

// has is whether the folder of faults has a file of that name.
func has(folder, name string) bool {
	_, err := os.Stat(filepath.Join(folder, name))
	return folder != "" && err == nil
}

// holding is the live tasks' repository whose saves the folder of faults holds.
type holding struct {
	repoport.Registry
	folder string
}

func (h holding) OwnRegistry(ctx context.Context) (*repoport.OwnRegistryResult, error) {
	ownResult, err := h.Registry.OwnRegistry(ctx)
	if err != nil || ownResult.Owned == nil {
		return ownResult, err
	}
	owned, busy := ownResult.Owned, ownResult.Busy
	return &repoport.OwnRegistryResult{
		Owned: waiting{owned, h.folder},
		Busy:  busy,
	}, err
}

type waiting struct {
	repoport.Owned
	folder string
}

func (w waiting) SaveRegistry(ctx context.Context, p repoport.SaveRegistryParams) error {
	for has(w.folder, "hold") {
		time.Sleep(10 * time.Millisecond)
	}
	return w.Owned.SaveRegistry(ctx, p)
}

// alone is every owner around the settings document in a process that has none.
type alone struct{}

func (alone) Withdraw(context.Context) (peerport.DocumentPublisher, error) { return alone{}, nil }
func (alone) Hold(context.Context) error                                   { return nil }
func (alone) Publish(context.Context, peerport.PublishParams) (bool, error) {
	return true, nil
}
func (alone) Amend(context.Context, peerport.AmendParams) (bool, error) {
	return false, nil
}
func (alone) Served() settings.Served { return settings.Served{Kind: settings.ServedNone} }
func (alone) Changed(context.Context, peerport.ChangedParams) (bool, error) {
	return false, nil
}

// HasApproval says that nothing was ever approved: a missing file is a first run.
func (alone) HasApproval(context.Context) (bool, error) { return false, nil }

// settingsDocument is the settings document of a state directory under its one
// writer. computer names the computer of a first run.
func settingsDocument(ctx context.Context, directory, computer string) (map[string]envelope.Method, error) {
	file, err := settingsrepo.Open(directory)
	if err != nil {
		return nil, err
	}
	writer := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "task-registry",
		Documents: file,
		History:   alone{},
		Tasks:     alone{},
		IDs:       firstComputer(computer),
		Deadlines: clock.System{},
	}))
	writer.Attach(alone{})
	writer.Initialize(ctx, false)
	return invocation.Open(container.SettingsCalls(writer, invocation.Claims()))
}

// operationsLog is the operations log of a state directory. No process runs
// here whose end it could read.
func operationsLog(ctx context.Context, directory, generation string) (auditrpc.Pipes, error) {
	served := auditcap.New(auditcap.Deps{
		Clock:      accessrepo.Clock{},
		Limits:     audit.Kept,
		Generation: generation,
		Gate:       &sync.Mutex{},
		Repository: auditrepo.New(auditrepo.Folder(directory), audit.Kept, time.Now),
		Ends:       unread{},
	})
	return auditrpc.Open(operationscap.New(ctx, operationscap.Deps{
		Log:    served,
		Timers: clock.System{},
		Gate:   &sync.Mutex{},
		Now:    time.Now,
	}))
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

// compose is the server and the one step that closes what it serves.
func compose(ctx context.Context, directory string, set faultSettings, diagnostic io.Writer) (*desktopserver.Server, lifetime.Step, error) {
	if !filepath.IsAbs(directory) {
		return nil, nil, errors.New("state directory")
	}
	files, err := registryrepo.New(directory)
	if err != nil {
		return nil, nil, err
	}
	lease, err := leaseclient.NewAdmission(directory, fixtureBuild)
	if err != nil {
		return nil, nil, err
	}
	// Every launch is its own backend lifetime, as in `farol serve`.
	generation, err := id.Random{}.New()
	if err != nil {
		return nil, nil, err
	}
	tasks := registrysvc.New(registrysvc.Deps{
		Setup:      taskSetup{},
		Repository: holding{files, set.faults},
		Lease:      lease,
		Now:        clock.System{}.Now,
		IDs:        identityclient.New(id.Random{}.New),
		Log:        log.New(diagnostic, "", 0),
		Gate:       &sync.Mutex{},
		Contexts:   noContexts{},
	})
	documents, err := settingsDocument(ctx, directory, generation)
	if err != nil {
		return nil, nil, err
	}
	ops, err := operationsLog(ctx, directory, generation)
	if err != nil {
		return nil, nil, err
	}
	closing := func() error {
		defer ops.Close()
		return tasks.CloseRegistry(context.Background())
	}
	live, err := invocation.Open(container.RegistryCalls(tasks))
	if err != nil {
		return nil, nil, err
	}
	methods, err := envelope.Merge(live, held(documents, set.faults), held(ops.Host(), set.faults))
	if err != nil {
		return nil, nil, err
	}
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    fixtureBuild,
		ProfileID:  fixtureProfile,
		Generation: generation,
		Methods:    methods,
	})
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

// faultSettings are what a test asks of the fixture.
type faultSettings struct {
	faults   string
	received string
}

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

func run(args []string, set faultSettings, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	in, err := record(in, set.received)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_record_failed")
		return 2
	}
	server, closing, err := compose(ctx, option(args, "--state-directory"), set, diagnostic)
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
	set := faultSettings{
		faults:   os.Getenv("TASK_REGISTRY_FAULTS"),
		received: os.Getenv("TASK_REGISTRY_RECEIVED"),
	}
	os.Exit(run(os.Args[1:], set, os.Stdin, os.Stdout, os.Stderr))
}

type firstComputer string

func (computer firstComputer) NewID() string {
	return string(computer)
}

// taskSetup is Computer's answer about the ChatGPT setup, which here always
// allows a new task.
type taskSetup struct{}

func (taskSetup) TaskReady(context.Context) bool {
	return true
}

// unread knows no process's end.
type unread struct{}

func (unread) ProcessEnd(context.Context, audit.Reference) *audit.Fact { return nil }

// noContexts keeps nothing of the tasks' conversations.
type noContexts struct{}

func (noContexts) Recover(context.Context, capabilityport.RecoverContextParams) (capabilityport.ContextRecovery, error) {
	return capabilityport.ContextRecovery{}, errors.New("no context")
}

func (noContexts) Delete(context.Context, string) error { return errors.New("no context") }
