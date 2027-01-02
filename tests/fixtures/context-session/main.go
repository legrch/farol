// Command context-session is a controlled test peer, never an application
// entry. It serves the real task.registry and task.context methods over the real
// registry, context owner and store, composed as boot composes them, so that the
// desktop's bridge can be held to them where `farol serve` cannot start: its
// native profile is macOS only. With a state directory it also serves the launch root
// under it, answers what the desktop observes of it, and admits this one
// connection as a member of it, whose only call is a stand-in for a workspace
// read. The launch a member joins with is prepared as it joins, as a start in
// the core prepares it. CONTEXT_SESSION_LEFT first lays what an earlier version
// left in the context store, and the task it is of. No window, provider or installed profile is opened.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	continuitycap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/continuity"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	registryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/registry"
	sessionrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/session"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/launchroot"
	"github.com/legrch/farol/tests/support/retained"
)

// fixtureBuild is what a plain `go build` of the product calls itself, so that
// a client names the two alike.
const fixtureBuild = "development"

// Entries is the file under the state directory that grows by one byte for
// each workspace read the launch root let through to its handler.
const Entries = "fixture-entries"

// member adds the launch root under a state directory to the methods, and
// answers what runs once every call of the connection has returned.
func member(directory string, methods map[string]envelope.Method) (func(), error) {
	launch, members, asked, err := launchroot.Open(directory)
	if err != nil {
		return nil, err
	}
	methods["computer.launch.observe"] = asked["computer.launch.observe"]
	live, ended := members(map[string]envelope.Method{"computer.workspace.read": {Handle: func(context.Context, envelope.Request) (*envelope.Outcome, error) {
		entries, err := os.OpenFile(filepath.Join(directory, Entries), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		_, err = entries.WriteString(".")
		if err := errors.Join(err, entries.Close()); err != nil {
			return nil, err
		}
		return envelope.Result(wire.Empty{}, nil)
	}}})
	join := live["computer.member.join"].Handle
	live["computer.member.join"] = envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body wire.ComputerMemberJoin
		if !joinBody(r, &body) {
			return envelope.InvalidRequest()
		}
		seen, err := launch.Revision(ctx)
		if err == nil {
			err = launch.Prepare(ctx, capabilityport.LifecyclePrepareParams{
				Digest: body.Digest,
				Seen:   seen,
			})
		}
		if err != nil {
			return nil, err
		}
		return join(ctx, r)
	}}
	maps.Copy(methods, live)
	return ended, nil
}

// joinBody admits the body of a member's join: a read, so it names no
// operation, and strict JSON of the closed wire shape.
func joinBody(r envelope.Request, body *wire.ComputerMemberJoin) bool {
	if r.OperationID != "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerMemberJoin", r.Body) != nil {
		return false
	}
	return json.Unmarshal(r.Body, body) == nil
}

// LeftTask is the task whose context the fixture lays.
const LeftTask = "0199c0de-0000-7000-8000-00000000f101"

// lay writes the context of one task as an earlier version left it: settled, or
// with a summary that was sent, never answered and fenced. Nothing is laid for
// "".
func lay(directory, left string) error {
	if left == "" {
		return nil
	}
	kept, err := sessionrepo.New(sessionrepo.Folder(directory), sessionrepo.Defaults())
	if err != nil {
		return err
	}
	binding := session.Binding{
		OwnerID:           "owner-desktop",
		TaskID:            LeftTask,
		HostThreadID:      LeftTask,
		SessionID:         LeftTask,
		ProviderProfileID: "profile-isolated-farol",
		ModelID:           "chatgpt",
		Mode:              "chatgpt",
	}
	ctx := context.Background()
	if err := kept.Save(ctx, repoport.ContextSaveParams{
		Next:  session.New(binding),
		Grant: nil,
	}); err != nil || left == "settled" {
		return err
	}
	layout := sessionrepo.Layout{Root: filepath.Join(directory, "context-continuity")}
	attempt := retained.Attempt(session.Attempt{
		OperationID:    "operation-left",
		Binding:        binding,
		Source:         session.CanonicalHistory,
		SourceBoundary: "message-left",
		Phase:          session.PossibleSend,
	})
	if err := retained.Write(sessionrepo.Keyed(layout.Attempts(binding), "operation-left"), attempt); err != nil {
		return err
	}
	// The fence takes the launch root, which a start of the product makes.
	if err := os.MkdirAll(filepath.Join(directory, "secure-mcp-connector", "computer-authority"), 0o700); err != nil {
		return err
	}
	fences, err := launchroot.Fences(directory)
	if err != nil {
		return err
	}
	return fences.Raise(ctx, clientport.RaiseParams{
		OperationID: "operation-left",
		TaskID:      LeftTask,
	})
}

// made answers the identities of the laid task.
type made []string

func (m *made) NewID() (string, error) {
	next := (*m)[0]
	*m = (*m)[1:]
	return next, nil
}

type silent struct{}

func (silent) Println(...any) {}

// live is the owner of the live tasks under a state directory, without one a
// registry that is never open.
func live(directory string, contexts *continuitycap.Capability) (*registrysvc.Service, error) {
	parts := registrysvc.Deps{
		Setup:    taskSetup{},
		Now:      clock.System{}.Now,
		IDs:      (&made{LeftTask, "session-left", "turn-left"}),
		Log:      silent{},
		Gate:     &sync.Mutex{},
		Contexts: contexts,
	}
	if directory == "" {
		return registrysvc.New(parts), nil
	}
	repository, err := registryrepo.New(directory)
	if err != nil {
		return nil, err
	}
	parts.Repository = repository
	parts.Lease, err = leaseclient.NewAdmission(directory, fixtureBuild)
	return registrysvc.New(parts), err
}

// admit keeps the laid task in the registry, as the earlier version did.
func admit(tasks *registrysvc.Service) error {
	ctx := context.Background()
	if _, err := tasks.Open(ctx, registrysvc.OpenCommand{}); err != nil {
		return err
	}
	_, err := tasks.Admit(ctx, registrysvc.AdmitCommand{})
	return err
}

// compose is the server and the one step that closes what it serves. Without a
// state directory there is no store, as in `farol serve`.
func compose(profile, directory string) (*desktopserver.Server, lifetime.Step, error) {
	left := os.Getenv("CONTEXT_SESSION_LEFT")
	if directory != "" {
		if err := lay(directory, left); err != nil {
			return nil, nil, err
		}
	}
	contexts, err := container.Contexts(func(build func(string) error) error {
		if directory == "" {
			return nil
		}
		return build(directory)
	}, launchroot.Fences)
	if err != nil {
		return nil, nil, err
	}
	tasks, err := live(directory, contexts)
	if err != nil {
		return nil, nil, err
	}
	if directory != "" && left != "" {
		if err := admit(tasks); err != nil {
			return nil, nil, err
		}
	}
	methods, err := invocation.Open(container.RegistryCalls(tasks))
	if err != nil {
		return nil, nil, err
	}
	ended := func() {}
	if directory != "" {
		if ended, err = member(directory, methods); err != nil {
			return nil, nil, err
		}
	}
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    fixtureBuild,
		ProfileID:  profile,
		Generation: "context-session-generation",
		Methods:    methods,
	})
	if err != nil {
		return nil, nil, err
	}
	return server, func() error {
		ended()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := tasks.SealContexts(ctx, registrysvc.SealContextsCommand{}); err != nil {
			return err
		}
		return tasks.Close(ctx, registrysvc.CloseCommand{})
	}, nil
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
	server, closing, err := compose(cmp.Or(option(args, "--profile"), "profile"), option(args, "--state-directory"))
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	err = server.Serve(context.Background(), in, out)
	if closeErr := closing(); err != nil || closeErr != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }

// taskSetup is Computer's answer about the ChatGPT setup, which here always
// allows a new task.
type taskSetup struct{}

func (taskSetup) TaskReady(context.Context) bool {
	return true
}
