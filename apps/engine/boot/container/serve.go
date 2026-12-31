package container

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// NewNativeRuntime composes the native application of one checked launch over
// its qualified profile, under the build that runs it, over the tunnel of this
// process. A failed composition closes everything it built.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation, buildID string, tunnel *tunnelcap.Capability, desktop *tunnelsvc.Service) (*container, error) {
	if err := launch.Check(ctx, generation, envelope.ValidID); err != nil {
		return nil, err
	}
	if err := recoverynative.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &container{buildID: buildID, profile: qualified, lifetime: desktoplifetime.NewLifetime(ctx), computers: computerOwners{tunnel: tunnel, desktopTunnel: desktop}}
	if err := runtime.start(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	return runtime, nil
}

// start runs the serve start in the order custody requires. A step opens a
// resource, verifies, wires, starts work or connects two parts; what a step
// opened is in owners before the next step that can fail. The areas exist only
// while this runs.
func (r *container) start(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) error {
	// wire: the owners of the launch root that the connector and the context
	// owner share.
	err := launch.State(r.openLaunchRoot)
	if err != nil {
		return err
	}
	// wire: the context of task conversations, which a connector start asks too.
	r.chat().contexts, err = Contexts(launch.State, r.launch.fences)
	if err != nil {
		return err
	}
	// verify: a fresh session goes past an inherited Stop of the launch root
	// before anything below creates a thing, and holds it until all of it ran.
	return r.begin(ctx, lifecyclesvc.BeginCommand{Fresh: launch.Fresh(), Drained: launch.PreviousHostDrainConfirmed}, func(ctx context.Context) error {
		lifetime := r.lifetime.Context()
		stores := &storageArea{buildID: r.buildID, generation: generation, launch: launch, owned: r}
		chats := newChat(lifetime, r, stores)
		computers := newComputer(lifetime, stores)
		settings := computers.settings()
		tasks := newTask(lifetime, r)

		// verify: the profile roots.
		stores.computer, stores.chat, err = r.profile.Roots()
		if err != nil {
			return err
		}
		// open: the Access Store.
		r.computer().store, err = accessrepo.OpenMode(ctx, launch.StoreMode, stores.computer.Path, stores.binding(), accessrepo.Clock{})
		if err != nil {
			return err
		}
		// open: the claim of a fresh session, which selects Chat's root.
		r.fresh, stores.chat, err = fresh.Start(ctx, launch.StartupMode, stores.chat, generation)
		if err != nil {
			return err
		}
		// wire: the close of a fresh session.
		r.chat().session = chats.session()
		// open: the Chat journal, over its handoff when this launch has one.
		err = stores.openJournal(ctx, chats)
		if err != nil {
			return err
		}
		// verify: the profile roots, again.
		if _, _, err := r.profile.Roots(); err != nil {
			return err
		}
		// wire: the browser exchange and Chat's browser over it.
		r.chat().browser, err = chats.exchange()
		if err != nil {
			return err
		}
		physical, err := chats.physical()
		if err != nil {
			return err
		}
		// open: the result store.
		r.chat().results, err = chats.openResults(ctx)
		if err != nil {
			return err
		}
		// start: the Chat lifecycle, which opens its journal.
		r.chat().lifecycle, err = chats.startLifecycle(ctx, physical)
		if err != nil {
			return err
		}
		// wire: the live turns.
		r.chat().conversations, err = chats.conversations()
		if err != nil {
			return err
		}
		// verify: the file policies.
		computers.files, err = computers.readPolicies()
		if err != nil {
			return err
		}
		// wire: Computer's ingress and connector, and the facts the desktop pushes.
		r.computer().desktopFacts, r.computer().slot = newAdmissions()
		r.computer().ingress, err = computers.ingress()
		if err != nil {
			return err
		}
		computers.confirmations = settingssvc.Confirmations{Settings: func() *settingssvc.Service { return r.computer().settings }, Hold: func(ctx context.Context) (func(), bool) { return r.computer().reserving.HoldChange(ctx) }, Now: time.Now}
		r.computer().connector, err = computers.connector()
		if err != nil {
			return err
		}
		// connect: the Stop owner, and Chat shared with the
		// read intents.
		r.computer().ingress.stopOwner = computers.stopOwner()
		err = ShareChat(r.chat().conversations, r.computer().ingress.held, r.computer().ingress.intents)
		if err != nil {
			return err
		}
		// open: the settings document, its mutation route and the folder commands.
		err = r.openSettings(ctx, settings)
		if err != nil {
			return err
		}
		// wire: Chat's history, when this start serves one.
		err = chats.openHistory()
		if err != nil {
			return err
		}
		// wire and connect: the selected Codex read and its offer to the connector,
		// when the launch selected one.
		launch.CodexRead.Compose(func(read tasklaunch.Read) {
			tasks.home, tasks.directory = launch.Home, launch.StateDirectory
			tasks.compose(r, read)
		})
		// wire: the owner of the ChatGPT tabs. Nothing is opened until the host asks.
		r.chat().tabs, err = tabs(launch.State, r.buildID, r.chat().contexts)
		if err != nil {
			return err
		}
		// wire: the ledger of one-shot ChatGPT operations and the owners beside it.
		err = r.openOperations(launch.State, r.buildID)
		if err != nil {
			return err
		}
		// verify: a fresh session still holds its claim.
		if err := r.fresh.Reverify(); err != nil {
			return err
		}
		return r.required(launch)
	})
}

// settleStop releases the original Stop an earlier run left unfinished. The
// store it asks is opened by the start this is asked after.
func (r *container) settleStop(ctx context.Context, proven bool) (bool, error) {
	return r.computer().store.SettleInheritedStop(ctx, proven)
}

// A relaunch starts an engine while the one before still ends.

// predecessorPatience is how long a start waits for the engine before it, for
// all its locks together. The launch root's owner waits as long for members, the
// first thing a fresh start asks, so the two do not add up. The desktop gives a
// start fifteen seconds.
const predecessorPatience = 5 * time.Second

// another is what a start says of a predecessor that stays.
const another = "another Farol is running with this profile"

// begin runs a start once its predecessor has let go of the store. A fresh
// start holds the launch root alone while it runs, and the predecessor needs
// that root to confirm its halt: waiting for the store while holding it would
// have each wait for the other.
func (r *container) begin(ctx context.Context, earlier lifecyclesvc.BeginCommand, start func(context.Context) error) error {
	computer, _, err := r.profile.Roots()
	if err != nil {
		return err
	}
	ctx = descriptor.AwaitPredecessor(ctx, time.Now().Add(predecessorPatience))
	err = accessrepo.Await(ctx, computer.Path)
	if err != nil {
		return descriptor.HeldBy(err, another)
	}
	_, err = lifecyclesvc.Starting(r.launch.lifetime, start, r.settleStop).Begin(ctx, earlier)
	return descriptor.HeldBy(err, another)
}
