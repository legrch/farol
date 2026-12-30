package container

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	recoverynative "github.com/legrch/farol/apps/engine/modules/chat/infra/native/recovery"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// NewNativeRuntime composes the native application of one checked launch over
// its qualified profile, under the build that runs it. A failed composition
// closes everything it built.
func NewNativeRuntime(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation, buildID string) (*nativeRuntime, error) {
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
	runtime := &nativeRuntime{buildID: buildID, owners: owners{profile: qualified}, lifetime: desktoplifetime.NewLifetime(ctx)}
	if err := runtime.start(ctx, launch, generation); err != nil {
		return nil, errors.Join(err, runtime.Close())
	}
	return runtime, nil
}

// start runs the serve start in the order custody requires. A step opens a
// resource, verifies, wires, starts work or connects two parts; what a step
// opened is in owners before the next step that can fail. The areas exist only
// while this runs.
func (r *nativeRuntime) start(ctx context.Context, launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config], generation string) error {
	// wire: the owners of the launch root that the connector and the context
	// owner share.
	err := launch.State(r.openLaunchRoot)
	if err != nil {
		return err
	}
	// wire: the context of task conversations, which a connector start asks too.
	r.contexts, err = Contexts(launch.State, r.launch.fences)
	if err != nil {
		return err
	}
	// verify: a fresh session goes past an inherited Stop of the launch root
	// before anything below creates a thing, and holds it until all of it ran.
	return r.begin(ctx, lifecyclesvc.BeginCommand{Fresh: launch.Fresh(), Drained: launch.PreviousHostDrainConfirmed}, func(ctx context.Context) error {
		lifetime := r.lifetime.Context()
		stores := &storageArea{buildID: r.buildID, generation: generation, launch: launch, owned: &r.owners}
		chats := newChat(lifetime, r, stores)
		computers := newComputer(lifetime, stores)
		settings := computers.settings()
		tasks := newTask(lifetime, &r.owners)

		// verify: the profile roots.
		stores.computer, stores.chat, err = r.profile.Roots()
		if err != nil {
			return err
		}
		// open: the Access Store.
		r.store, err = accessrepo.OpenMode(ctx, launch.StoreMode, stores.computer.Path, stores.binding(), accessrepo.Clock{})
		if err != nil {
			return err
		}
		// open: the claim of a fresh session, which selects Chat's root.
		r.fresh, stores.chat, err = fresh.Start(ctx, launch.StartupMode, stores.chat, generation)
		if err != nil {
			return err
		}
		// wire: the close of a fresh session.
		r.session = chats.session()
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
		r.browser, err = chats.exchange()
		if err != nil {
			return err
		}
		physical, err := chats.physical()
		if err != nil {
			return err
		}
		// open: the result store.
		r.results, err = chats.openResults(ctx)
		if err != nil {
			return err
		}
		// start: the Chat lifecycle, which opens its journal.
		r.chat, err = chats.startLifecycle(ctx, physical)
		if err != nil {
			return err
		}
		// wire: the live turns.
		r.conversations, err = chats.conversations()
		if err != nil {
			return err
		}
		// verify: the file policies.
		computers.files, err = computers.readPolicies()
		if err != nil {
			return err
		}
		// wire: Computer's ingress and connector, and the facts the desktop pushes.
		r.desktopFacts, r.slot = newAdmissions()
		r.ingress, err = computers.ingress()
		if err != nil {
			return err
		}
		computers.confirmations = settingssvc.Confirmations{Settings: func() *settingssvc.Service { return r.settings }, Hold: func(ctx context.Context) (func(), bool) { return r.reserving.HoldChange(ctx) }, Now: time.Now}
		r.connector, err = computers.connector()
		if err != nil {
			return err
		}
		// connect: the Stop owner, and Chat shared with the
		// read intents.
		r.ingress.stopOwner = computers.stopOwner()
		err = ShareChat(r.conversations, r.ingress.held, r.ingress.intents)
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
			tasks.compose(r, read)
		})
		// wire: the owner of the live tasks. Nothing is opened until the host asks.
		r.liveTasks, err = tasks.liveTasks(launch.State, r.buildID, r.contexts)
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

// Close releases only this lifetime's descriptors once. It neither unlinks a
// journal claim nor qualifies clean retirement. EOF/exit alone cannot authorize
// reopen, admission restoration, a new root or recovery of an unknown publication.
// Previous-session successors retain their receipt/ACK/terminal requirements.
// Fresh admission qualifies new owners separately and never reopens this session.
// The order spans Task, Computer and Chat, so it stays with the runtime.
func (r *nativeRuntime) Close() error { return desktoplifetime.Owned(r, (*nativeRuntime).release)() }

func (r *nativeRuntime) release() error {
	closed := r.lifetime.Close(
		func() error { r.historyAuthority.Close(); return nil },
		r.lifetime.Cancel,
		// Nothing is started or checked by itself any more.
		desktoplifetime.Owned(r.folderAdmissions.Guide, sealGuide),
		desktoplifetime.Owned(r.connection, closeConnection),
		desktoplifetime.Owned(r.folderAdmissions.Guide, closeGuide),
		desktoplifetime.Owned(r.settings, settingssvc.RetireSettings),
		// Close admission under the ledger lock before joining native and terminal work.
		desktoplifetime.Owned(r.mutations, (*writeOwner).StopSelfTest),
		desktoplifetime.Owned(r.stageOwner, (*stageinfra.Owner).Close),
		desktoplifetime.Owned(r.mutations, (*writeOwner).JoinSelfTest),
		r.withdrawAndCloseRead,
		desktoplifetime.Owned(r.connector, (*Connector).Shutdown),
		desktoplifetime.Owned(r.mutations, (*writeOwner).JoinCollectors),
		desktoplifetime.Owned(r.chat, func(s *chatlifecycle.Service) error {
			_, err := s.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{})
			return err
		}),
		// The contexts and the live tasks go once all work of the run is joined, and
		// before the claim and the profile, which a successor takes first.
		sealContexts(r.liveTasks),
		desktoplifetime.Owned(r.liveTasks, func(s *registry.Service) error {
			_, err := s.Close(context.Background(), registry.CloseCommand{})
			return err
		}),
		desktoplifetime.Owned(r.results, (*result.Native).Close),
		desktoplifetime.Owned(r.journal, (*chatrepo.Repository).Close),
		r.handOver,
		desktoplifetime.Owned(r.profile, (*profile.Qualified).Close),
	)
	// Last: how the stop the closing flush began ended.
	_ = desktoplifetime.Owned(r.connector, func(c *Connector) error { c.Stopped(closed); return nil })()
	return closed
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it.
func (r *nativeRuntime) freezeForRetirement(ctx context.Context) (repo.CleanRetirement, error) {
	// Task's original selected read/client and every read handler must be
	// joined before Chat retirement can snapshot or publish any receipt.
	if err := r.closeOwnWork(); err != nil {
		return nil, err
	}
	// Join all original publication/admission IO, then permanently close that
	// existing owner before any retirement snapshot. Later negative withdrawal
	// for the Settings pump remains possible, never publication.
	if err := r.ingress.freezeForRetirement(ctx); err != nil {
		return nil, err
	}
	// Close the reader before any retirement IO. This releases its gate before
	// Capture takes the handoff gate; no reverse lock ordering.
	r.historyAuthority.Close()
	if _, err := r.settingsDelivery.FreezeForRetirement(ctx, delivery.FreezeForRetirementCommand{}); err != nil {
		return nil, err
	}
	commands := r.connector.Commands()
	if err := commands.DrainProcesses(ctx); err != nil {
		return nil, err
	}
	if err := r.mutations.Retire(); err != nil {
		return nil, err
	}
	// No context is written after this, or nothing is retired.
	if _, err := r.liveTasks.SealContexts(ctx, registry.SealContextsCommand{}); err != nil {
		return nil, err
	}
	if _, err := r.chat.FreezeAdmissions(ctx, chatlifecycle.FreezeAdmissionsCommand{}); err != nil {
		return nil, err
	}
	retired, err := chatlifecycle.Retire(ctx, r.chat)
	if err != nil {
		return nil, err
	}
	if err := r.browser.QuiescePolling(); err != nil {
		return nil, err
	}
	retireDocument := desktoplifetime.Owned(r.settings, settingssvc.RetireSettings)
	if err := retireDocument(); err != nil {
		return nil, err
	}
	return retired, nil
}

// withdrawAndCloseRead ends the access of a closing run before it waits for the
// selected Codex read. The changes of the handoff end first, for what they came
// to is recorded under the publication.
func (r *nativeRuntime) withdrawAndCloseRead() error {
	r.handoff.Settle(context.Background())
	withdrawn := desktoplifetime.Owned(r.ingress, func(s *ComputerIngress) error {
		_, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
		return err
	})()
	return errors.Join(withdrawn, r.closeCodexRead())
}

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection and with the settings, before anything a start or a
// publication would write to is frozen.
func (r *nativeRuntime) closeOwnWork() error {
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	err := errors.Join(
		desktoplifetime.Owned(r.folderAdmissions.Guide, sealGuide)(),
		desktoplifetime.Owned(r.connection, closeConnection)(),
		desktoplifetime.Owned(r.folderAdmissions.Guide, closeGuide)(),
	)
	if err != nil {
		return err
	}
	return desktoplifetime.Owned(r.settings, settingssvc.StopOwnWork)()
}

// settleStop releases the original Stop an earlier run left unfinished. The
// store it asks is opened by the start this is asked after.
func (r *nativeRuntime) settleStop(ctx context.Context, proven bool) (bool, error) {
	return r.store.SettleInheritedStop(ctx, proven)
}

// releaseStore ends the tunnel client of this run and only then lets go of the
// profile's store, which the next core takes before it settles what this one
// left unknown. Where the client's end is not confirmed the store stays held
// until this process ends, which also closes the pipe of the client's anchor.
func (r *nativeRuntime) releaseStore() error {
	err := desktoplifetime.Owned(r.tunnel, closeTunnel)()
	if err != nil {
		return err
	}
	return desktoplifetime.Owned(r.store, (*accessrepo.Store).Close)()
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
func (r *nativeRuntime) begin(ctx context.Context, earlier lifecyclesvc.BeginCommand, start func(context.Context) error) error {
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

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (r *nativeRuntime) handOver() error {
	return errors.Join(
		r.releaseStore(),
		desktoplifetime.Owned(r.handoffRepo, (*handoffrepo.Repository).Close)(),
		desktoplifetime.Owned(r.fresh, (*fresh.Session).Close)(),
		desktoplifetime.Owned(r.mutationStore, (*mutationrepo.Repository).Close)(),
	)
}

func sealGuide(s *guidesvc.Service) error {
	_, err := s.Close(context.Background(), guidesvc.CloseCommand{SealOnly: true})
	return err
}

func closeGuide(s *guidesvc.Service) error {
	_, err := s.Close(context.Background(), guidesvc.CloseCommand{})
	return err
}

// closeConnection ends what Farol does by itself with the connection. It stops
// no connector: the tunnel ends with its own owner.
func closeConnection(s *connectionsvc.Service) error {
	_, err := s.Close(context.Background(), connectionsvc.CloseCommand{})
	return err
}

// closeTunnel ends the tunnel client and joins its calls.
func closeTunnel(s *tunnelsvc.Service) error {
	_, err := s.Close(context.Background(), tunnelsvc.CloseCommand{})
	return err
}
