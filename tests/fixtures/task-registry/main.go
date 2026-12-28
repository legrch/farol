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
	"cmp"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	auditdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/audit"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	auditrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/audit"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	stored "github.com/legrch/farol/apps/engine/modules/task/domain/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	repository "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
)

const fixtureBuild = "task-registry-peer"

// has is whether the folder of faults has a file of that name.
func has(folder, name string) bool {
	_, err := os.Stat(filepath.Join(folder, name))
	return folder != "" && err == nil
}

// holding is the live tasks' repository whose saves the folder of faults holds.
type holding struct {
	taskrepo.Registry
	folder string
}

func (h holding) Own(ctx context.Context) (taskrepo.Owned, bool, error) {
	owned, busy, err := h.Registry.Own(ctx)
	if owned == nil {
		return owned, busy, err
	}
	return waiting{owned, h.folder}, busy, err
}

type waiting struct {
	taskrepo.Owned
	folder string
}

func (w waiting) Save(ctx context.Context, state stored.Stored, at time.Time, hold taskrepo.Hold) error {
	for has(w.folder, "hold") {
		time.Sleep(10 * time.Millisecond)
	}
	return w.Owned.Save(ctx, state, at, hold)
}

// alone is every owner around the settings document in a process that has none.
type alone struct{}

func (alone) Withdraw(context.Context) (peer.DocumentPublisher, error) { return alone{}, nil }
func (alone) Hold(context.Context) error                               { return nil }
func (alone) Publish(context.Context, *document.Object, *domain.Controls) (bool, error) {
	return true, nil
}
func (alone) Amend(context.Context, *document.Object, *domain.Controls) (bool, error) {
	return false, nil
}
func (alone) Served() peer.Served { return peer.Served{Kind: peer.ServedNone} }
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
		parts.Repository = holding{files, set.faults}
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
	var closing lifetime.Step = func() error {
		_, err := tasks.Close(context.Background(), owner.CloseCommand{})
		return err
	}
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
	live, err := invocation.Open(bind.Registry(tasks))
	if err != nil {
		return nil, nil, err
	}
	methods, err := envelope.Merge(live, held(documents, set.faults), held(logged, set.faults))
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
type settings struct{ faults, received string }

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
	server, closing, err := compose(ctx, cmp.Or(option(args, "--profile"), "profile"), option(args, "--state-directory"), set, diagnostic)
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
	set := settings{faults: os.Getenv("TASK_REGISTRY_FAULTS"), received: os.Getenv("TASK_REGISTRY_RECEIVED")}
	os.Exit(run(os.Args[1:], set, os.Stdin, os.Stdout, os.Stderr))
}
