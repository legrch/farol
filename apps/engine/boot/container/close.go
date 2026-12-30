package container

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// Close releases only this lifetime's descriptors once. It neither unlinks a
// journal claim nor qualifies clean retirement. EOF/exit alone cannot authorize
// reopen, admission restoration, a new root or recovery of an unknown publication.
// Previous-session successors retain their receipt/ACK/terminal requirements.
// Fresh admission qualifies new owners separately and never reopens this session.
// The order spans Task, Computer and Chat, so it stays with the runtime.
func (r *container) Close() error { return desktoplifetime.Owned(r, (*container).release)() }

func (r *container) release() error {
	chats, computers := r.chat(), r.computer()
	closed := r.lifetime.Close(
		func() error { chats.historyAuthority.Close(); return nil },
		r.lifetime.Cancel,
		// Nothing is started or checked by itself any more.
		desktoplifetime.Owned(computers.folderAdmissions.Guide, sealGuide),
		desktoplifetime.Owned(computers.connection, closeConnection),
		desktoplifetime.Owned(computers.folderAdmissions.Guide, closeGuide),
		desktoplifetime.Owned(computers.settings, settingssvc.RetireSettings),
		// Close admission under the ledger lock before joining native and terminal work.
		desktoplifetime.Owned(computers.mutations, (*writeOwner).StopSelfTest),
		desktoplifetime.Owned(computers.stageOwner, (*stageinfra.Owner).Close),
		desktoplifetime.Owned(computers.mutations, (*writeOwner).JoinSelfTest),
		r.withdrawAndCloseRead,
		desktoplifetime.Owned(computers.connector, (*Connector).Shutdown),
		desktoplifetime.Owned(computers.mutations, (*writeOwner).JoinCollectors),
		desktoplifetime.Owned(chats.lifecycle, func(s *chatlifecycle.Service) error {
			_, err := s.FreezeAdmissions(context.Background(), chatlifecycle.FreezeAdmissionsCommand{})
			return err
		}),
		// The contexts and the live tasks go once all work of the run is joined, and
		// before the claim and the profile, which a successor takes first.
		sealContexts(chats.tabs),
		desktoplifetime.Owned(chats.tabs, func(s *registry.Service) error {
			_, err := s.Close(context.Background(), registry.CloseCommand{})
			return err
		}),
		desktoplifetime.Owned(chats.results, (*result.Native).Close),
		desktoplifetime.Owned(chats.journal, (*chatrepo.Repository).Close),
		r.handOver,
		desktoplifetime.Owned(r.profile, (*profile.Qualified).Close),
	)
	// Last: how the stop the closing flush began ended.
	_ = desktoplifetime.Owned(computers.connector, func(c *Connector) error { c.Stopped(closed); return nil })()
	return closed
}

// freezeForRetirement joins and freezes every owner of this runtime, in the one
// order retirement and a fresh-session close share, and returns Chat's clean
// retirement. The order spans Task, Computer and Chat, so it stays with the
// runtime lifetime. The first failed step ends it.
func (r *container) freezeForRetirement(ctx context.Context) (repo.CleanRetirement, error) {
	chats, computers := r.chat(), r.computer()
	// Task's original selected read/client and every read handler must be
	// joined before Chat retirement can snapshot or publish any receipt.
	if err := r.closeOwnWork(); err != nil {
		return nil, err
	}
	// Join all original publication/admission IO, then permanently close that
	// existing owner before any retirement snapshot. Later negative withdrawal
	// for the Settings pump remains possible, never publication.
	if err := computers.ingress.freezeForRetirement(ctx); err != nil {
		return nil, err
	}
	// Close the reader before any retirement IO. This releases its gate before
	// Capture takes the handoff gate; no reverse lock ordering.
	chats.historyAuthority.Close()
	if _, err := computers.settingsDelivery.FreezeForRetirement(ctx, delivery.FreezeForRetirementCommand{}); err != nil {
		return nil, err
	}
	commands := computers.connector.Commands()
	if err := commands.DrainProcesses(ctx); err != nil {
		return nil, err
	}
	if err := computers.mutations.Retire(); err != nil {
		return nil, err
	}
	// No context is written after this, or nothing is retired.
	if _, err := chats.tabs.SealContexts(ctx, registry.SealContextsCommand{}); err != nil {
		return nil, err
	}
	if _, err := chats.lifecycle.FreezeAdmissions(ctx, chatlifecycle.FreezeAdmissionsCommand{}); err != nil {
		return nil, err
	}
	retired, err := chatlifecycle.Retire(ctx, chats.lifecycle)
	if err != nil {
		return nil, err
	}
	if err := chats.browser.QuiescePolling(); err != nil {
		return nil, err
	}
	retireDocument := desktoplifetime.Owned(computers.settings, settingssvc.RetireSettings)
	if err := retireDocument(); err != nil {
		return nil, err
	}
	return retired, nil
}

// withdrawAndCloseRead ends the access of a closing run before it waits for the
// selected Codex read. The changes of the handoff end first, for what they came
// to is recorded under the publication.
func (r *container) withdrawAndCloseRead() error {
	computers, tasks := r.computer(), r.task()
	tasks.handoff.Settle(context.Background())
	withdrawn := desktoplifetime.Owned(computers.ingress, func(s *ComputerIngress) error {
		_, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
		return err
	})()
	return errors.Join(withdrawn, r.closeCodexRead())
}

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection and with the settings, before anything a start or a
// publication would write to is frozen.
func (r *container) closeOwnWork() error {
	computers := r.computer()
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	err := errors.Join(
		desktoplifetime.Owned(computers.folderAdmissions.Guide, sealGuide)(),
		desktoplifetime.Owned(computers.connection, closeConnection)(),
		desktoplifetime.Owned(computers.folderAdmissions.Guide, closeGuide)(),
	)
	if err != nil {
		return err
	}
	return desktoplifetime.Owned(computers.settings, settingssvc.StopOwnWork)()
}

// closeCodexRead shuts the read before the handoff ends the lifetime they share,
// ends the handoff, which joins its calls, and then ends the read, which lets go
// of the scratch. Each is asked whatever the one before it said, and what every
// one of them left is told.
func (r *container) closeCodexRead() error {
	tasks := r.task()
	_, shut := tasks.codexRead.Shut(context.Background(), selection.ShutCommand{})
	retired := tasks.handoff.Retire(context.Background())
	_, err := tasks.codexRead.Close(context.Background(), selection.CloseCommand{})
	return errors.Join(shut, retired, err)
}

// releaseStore ends the tunnel client of this run and only then lets go of the
// profile's store, which the next core takes before it settles what this one
// left unknown. Where the client's end is not confirmed the store stays held
// until this process ends, which also closes the pipe of the client's anchor.
func (r *container) releaseStore() error {
	computers := r.computer()
	err := desktoplifetime.Owned(computers.tunnel, closeTunnel)()
	if err != nil {
		return err
	}
	return desktoplifetime.Owned(computers.store, (*accessrepo.Store).Close)()
}

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (r *container) handOver() error {
	chats, computers := r.chat(), r.computer()
	return errors.Join(
		r.releaseStore(),
		desktoplifetime.Owned(chats.handoffRepo, (*handoffrepo.Repository).Close)(),
		desktoplifetime.Owned(r.fresh, (*fresh.Session).Close)(),
		desktoplifetime.Owned(computers.mutationStore, (*mutationrepo.Repository).Close)(),
	)
}

// sealContexts is the close step of their recovery and removal: none begins
// after it, and no write follows it.
func sealContexts(tabs *registry.Service) desktoplifetime.Step {
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err := tabs.SealContexts(ctx, registry.SealContextsCommand{})
		return err
	}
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
