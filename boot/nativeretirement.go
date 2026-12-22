package boot

import (
	"context"
	"errors"
	"sync"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	handoff "github.com/legrch/farol/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	chatsession "github.com/legrch/farol/modules/chat/app/services/session"
	retirementdesktop "github.com/legrch/farol/modules/chat/desktop/retirement"
	sessiondesktop "github.com/legrch/farol/modules/chat/desktop/session"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/transport/desktop"
)

// Composition retains the actual owner receipt; the Chat handoff service owns
// publication, ACK, terminal and successor policy. No journal projection is
// promoted to a proof here. Completed Chat turns require exact durable results,
// explicit delivery ACK, and independently confirmed browser settlement.
// mu, attempted and publication are the cells of the one retirement, read and
// written only by that service under mu.
type nativeRetirement struct {
	mu                         sync.Mutex
	binding                    chatport.HandoffBinding
	repo                       *handoffrepo.Repository
	service                    *handoff.Service
	attempted                  bool
	previousHostDrainConfirmed bool
	publication                *chatport.HandoffPublication
	history                    *handoff.HistoryOrigin
}

func handoffRoots(launch NativeLaunch, chat NativeRoot) handoffrepo.Roots {
	return handoffrepo.Roots{
		ProfileID: launch.Profile.ProfileID,
		Parent:    handoffrepo.Root{Path: launch.Profile.Root, Identity: chatport.JournalRoot{Device: launch.Profile.Device, Inode: launch.Profile.Inode, OwnerUID: chat.OwnerUID}},
		Chat:      handoffrepo.Root{Path: chat.Path, Identity: chatport.JournalRoot{Device: chat.Device, Inode: chat.Inode, OwnerUID: chat.OwnerUID}},
	}
}

func newNativeRetirement(ctx context.Context, launch NativeLaunch, generation string, chat NativeRoot) (*nativeRetirement, error) {
	roots := handoffRoots(launch, chat)
	repo, err := handoffrepo.New(ctx, roots)
	if err != nil {
		return nil, err
	}
	service, err := handoff.New(repo)
	if err != nil {
		return nil, errors.Join(err, repo.Close())
	}
	return &nativeRetirement{
		binding: chatport.HandoffBinding{ProfileID: roots.ProfileID, BackendGeneration: generation, BuildID: BuildID, HostLifetimeID: launch.HostLifetimeID, ChildLaunchID: launch.ChildLaunchID, ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity},
		repo:    repo, service: service, previousHostDrainConfirmed: launch.PreviousHostDrainConfirmed,
	}, nil
}

// openJournal opens this backend's journal through the handoff owner's rule and
// keeps the history origin of a consumed predecessor.
func (r *nativeRetirement) openJournal(ctx context.Context, mode string, root chatrepo.Root, limits chatrepo.Limits) (*chatrepo.Repository, error) {
	journal := &chatrepo.Opening{Root: root, Limits: limits}
	opened, err := r.service.Open(ctx, handoff.OpenCommand{Mode: chatport.StoreMode(mode), Binding: r.binding, PreviousHostDrainConfirmed: r.previousHostDrainConfirmed, NewAttempt: desktop.NewID, Journal: journal})
	if err != nil {
		return nil, err
	}
	r.history = opened.History
	return journal.Journal, nil
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it.
func (r *NativeRuntime) freezeForRetirement(ctx context.Context) (chatport.CleanRetirement, error) {
	// Task's original selected read/client and every read handler must be
	// joined before Chat retirement can snapshot or publish any receipt.
	if err := r.closeCodexRead(); err != nil {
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
	if err := r.connector.drainProcessesForRetirement(ctx); err != nil {
		return nil, err
	}
	if err := r.mutations.freezeForRetirement(); err != nil {
		return nil, err
	}
	if _, err := r.chat.FreezeAdmissions(ctx, chatlifecycle.FreezeAdmissionsCommand{}); err != nil {
		return nil, err
	}
	origin, err := r.chat.Retire(ctx)
	if err != nil {
		return nil, err
	}
	if err := r.browser.QuiescePolling(); err != nil {
		return nil, err
	}
	if r.settingsStore != nil {
		if err := r.settingsStore.QuiescePolling(); err != nil {
			return nil, err
		}
	}
	return origin, nil
}

// drainSession is the same sequence for a fresh session, which publishes no
// receipt of its retirement.
func (r *NativeRuntime) drainSession(ctx context.Context) error {
	_, err := r.freezeForRetirement(ctx)
	return err
}

func (r *NativeRuntime) retirementMethods() map[string]desktop.Method {
	state := r.retirement
	return retirementdesktop.Methods(handoff.NewRetirement(handoff.RetirementDependencies{Gate: &state.mu, Attempted: &state.attempted, Publication: &state.publication, Owner: state.service, Binding: state.binding, Freeze: r.freezeForRetirement, Release: r.closeCodexRead}))
}

func (r *NativeRuntime) freshSessionMethods() map[string]desktop.Method {
	return sessiondesktop.Methods(chatsession.New(chatsession.Dependencies{Gate: &r.freshCloseMu, Attempted: &r.freshCloseAttempted, Claim: r.fresh, Drain: r.drainSession}), r.historicalProcessUnknown)
}
