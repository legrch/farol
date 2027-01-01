package container

import (
	"context"
	"errors"

	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	computerlaunch "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// NewNativeRuntime composes the native application of one checked launch over
// its qualified profile, under the build that runs it, over the tunnel of this
// process. A failed composition closes everything it built.
func NewNativeRuntime(ctx context.Context, launch computerlaunch.Launch[*tasklaunch.Read, *shell.Config], generation, buildID string, conduit *tunnelcap.Capability, desktop *tunnel.Service) (*container, error) {
	if err := launch.Check(ctx, generation, envelope.ValidID); err != nil {
		return nil, err
	}
	if err := recovery.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &container{buildID: buildID, profile: qualified, lifetime: desktoplifetime.NewLifetime(ctx), computers: computerOwners{tunnel: conduit, desktopTunnel: desktop}}
	if err := runtime.start(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	return runtime, nil
}

// start runs the serve start in the order custody requires. A step opens a
// resource, verifies, wires, starts work or connects two parts; what a step
// opened is in owners before the next step that can fail. The areas exist only
// while this runs.
func (r *container) start(ctx context.Context, launch computerlaunch.Launch[*tasklaunch.Read, *shell.Config], generation string) error {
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
	return r.begin(ctx, launch.Fresh(), launch.PreviousHostDrainConfirmed, func(ctx context.Context) error {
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
		r.computer().store, err = access.OpenMode(ctx, launch.StoreMode, stores.computer.Path, stores.binding(), access.Clock{})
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
		// wire and connect: the coding tasks and their offer to the connector, when
		// the launch selected a Codex host slot.
		launch.CodexRead.Compose(func(read tasklaunch.Read) {
			tasks.home, tasks.directory = launch.Home, launch.StateDirectory
			tasks.compose(r, read)
		})
		// wire: the owner of the ChatGPT tabs. Nothing is opened until the host asks.
		computerChat := conversationpeer.New(conversation.New(r.computer().settings))
		r.chat().tabs, err = tabs(launch.State, r.buildID, r.chat().contexts, computerChat)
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

// begin runs a start once its predecessor has let go of the store.
func (r *container) begin(ctx context.Context, initial, drained bool, start func(context.Context) error) error {
	computer, _, err := r.profile.Roots()
	if err != nil {
		return err
	}
	before := lifecycle.Predecessor{Root: computer.Path, Await: access.Await, HeldBy: descriptor.HeldBy}
	return r.launch.lifetime.Relaunch(ctx, before, initial, drained, start, r.settleStop)
}
