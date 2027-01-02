package container

import (
	"context"
	"errors"
	goruntime "runtime"

	chatconversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	recoveryrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/recovery"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	computerconversationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	versionssvc "github.com/legrch/farol/apps/engine/modules/release/app/services/versions"
	versionsjob "github.com/legrch/farol/apps/engine/modules/release/inbound/jobs/versions"
	versionsrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/versions"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// NewNativeRuntime composes the native application of one checked launch over
// its qualified profile, under the build that runs it, over the tunnel of this
// process. A failed composition closes everything it built.
func NewNativeRuntime(ctx context.Context, launch computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config], generation, buildID string, conduit *tunnelcap.Capability, desktop *tunnelsvc.Service) (*container, error) {
	if err := launch.Check(ctx, generation, envelope.ValidID); err != nil {
		return nil, err
	}
	if err := recoveryrepo.RefusePending(launch.Profile); err != nil {
		return nil, err
	}
	qualified, err := profile.Qualify(launch.Profile)
	if err != nil {
		return nil, err
	}
	runtime := &container{
		buildID:  buildID,
		profile:  qualified,
		lifetime: desktoplifetime.NewLifetime(ctx),
		computers: computerOwners{
			tunnel:        conduit,
			desktopTunnel: desktop,
		},
	}
	if err := runtime.start(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	// start: the removal of old versions, once everything else has started.
	runtime.removal = versionsjob.Start(runtime.lifetime.Context(), goruntime.GOOS, launch.Home, launch.StateDirectory, oldVersions(qualified))
	return runtime, nil
}

// oldVersions composes the job that removes the old versions of one profile,
// opened through the launch's qualified profile.
func oldVersions(source versionsrepo.Source) func(folder string) *versionsjob.Job {
	return func(folder string) *versionsjob.Job {
		return versionsjob.New(versionssvc.New(complete(versionssvc.Deps{Versions: versionsrepo.New(source, folder)})), systemclock.System{})
	}
}

// start runs the serve start in the order custody requires. A step opens a
// resource, verifies, wires, starts work or connects two parts; what a step
// opened is in owners before the next step that can fail. The areas exist only
// while this runs.
func (r *container) start(ctx context.Context, launch computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config], generation string) error {
	// wire: the owners of the launch root that the connector and the context
	// owner share.
	err := r.openLaunchRoot(launch.StateDirectory)
	if err != nil {
		return err
	}
	// wire: the context of task conversations, which a connector start asks too.
	r.chat().contexts, err = Contexts(launch.StateDirectory, r.launch.fences)
	if err != nil {
		return err
	}
	// verify: a fresh session goes past an inherited Stop of the launch root
	// before anything below creates a thing, and holds it until all of it ran.
	return r.begin(ctx, launch.Fresh(), launch.PreviousHostDrainConfirmed, func(ctx context.Context) error {
		lifetime := r.lifetime.Context()
		stores := &storageArea{
			buildID:    r.buildID,
			generation: generation,
			launch:     launch,
			owned:      r,
		}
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
		r.fresh, stores.chat, err = freshrepo.Start(ctx, launch.StartupMode, stores.chat, generation)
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
		r.computer().chatGPT, err = computers.connector()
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
		launch.CodexRead.Compose(func(read tasklaunchcli.Read) {
			tasks.home, tasks.directory = launch.Home, launch.StateDirectory
			tasks.compose(r, read)
		})
		// wire: the owner of the ChatGPT tabs. Nothing is opened until the host asks.
		computerChat := chatconversationpeer.New(computerconversationpeer.New(r.computer().settings))
		r.chat().tabs, err = tabs(launch.StateDirectory, r.buildID, r.chat().contexts, computerChat)
		if err != nil {
			return err
		}
		// wire: the ledger of one-shot ChatGPT operations and the owners beside it.
		err = r.openOperations(launch.StateDirectory, r.buildID)
		if err != nil {
			return err
		}
		// verify: a fresh session still holds its claim.
		if err := r.fresh.Reverify(); err != nil {
			return err
		}
		if err := r.required(launch); err != nil {
			return err
		}
		return r.startLocal(launch.StateDirectory)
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
	before := accessrepo.Predecessor{Root: computer.Path}
	return r.launch.lifetime.Relaunch(ctx, before, initial, drained, start, r.settleStop)
}
