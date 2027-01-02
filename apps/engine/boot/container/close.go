package container

import (
	"context"

	draincap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/drain"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	freshrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	versionsjob "github.com/legrch/farol/apps/engine/modules/release/inbound/jobs/versions"
	systemclock "github.com/legrch/farol/pkg/clock"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// Close ends this run. The order spans Task, Computer and Chat, and Chat's drain
// capability owns it.
func (r *container) Close() error {
	return desktoplifetime.Owned(r, func(r *container) error { return r.ending().Close() })()
}

// ending names the owners of this run to the drain capability. Each method reads
// its owner when it is called, for owners are made after this has named them.
func (r *container) ending() *draincap.Capability {
	chats, computers, tasks := r.chat(), r.computer(), r.task()
	shutdown := shutdownRun{
		lifetime:  &r.lifetime,
		computers: computers,
		profile:   &r.profile,
		removal:   &r.removal,
	}
	return draincap.New(complete(draincap.Deps{
		Run:       shutdown,
		Deadlines: systemclock.System{},
		Listener:  shutdown,
		Chat: chatEnd{
			chats: chats,
			fresh: &r.fresh,
		},
		Computer: computerEnd{computers: computers},
		Task:     taskEnd{tasks: tasks},
	}))
}

type shutdownRun struct {
	computers *computerOwners
	lifetime  *desktoplifetime.Lifetime
	profile   **profile.Qualified
	removal   **versionsjob.Running
}

func (s shutdownRun) Close(release func() error) error {
	return s.lifetime.Close(release, s.joinRemoval)
}

// joinRemoval waits for the removal of old versions, which the end of the
// lifetime stops. What it ended with is dropped: a removal that failed or was
// cut short neither fails the close nor is shown, and the next start tries
// again.
func (s shutdownRun) joinRemoval() error {
	_ = desktoplifetime.Owned(*s.removal, (*versionsjob.Running).Join)()
	return nil
}

func (s shutdownRun) CancelLifetime(context.Context) error {
	return s.lifetime.Cancel()
}

func (s shutdownRun) CloseProfile(context.Context) error {
	return desktoplifetime.Owned(*s.profile, (*profile.Qualified).Close)()
}

func (s shutdownRun) Stopped(closed error) {
	_ = desktoplifetime.Owned(s.computers.shared, func(c *ConnectorParts) error { c.Stopped(closed); return nil })()
}

// chatEnd ends the owners of Chat.
type chatEnd struct {
	chats *chatOwners
	fresh **freshrepo.Repo
}

func (e chatEnd) RevokeHistory(context.Context) error {
	e.chats.historyAuthority.Close()
	return nil
}

func (e chatEnd) FreezeAdmissions(ctx context.Context) error {
	return desktoplifetime.Owned(e.chats.lifecycle, func(s *lifecyclecap.Capability) error { return s.FreezeAdmissions(ctx) })()
}

func (e chatEnd) RetireJournal(ctx context.Context) (repoport.CleanRetirement, error) {
	return e.chats.lifecycle.Retire(ctx)
}

func (e chatEnd) QuiesceBrowser(context.Context) error {
	return e.chats.browser.QuiescePolling()
}

func (e chatEnd) SealContexts(ctx context.Context) error {
	return e.chats.tabs.SealContexts(ctx)
}

func (e chatEnd) CloseTabs(ctx context.Context) error {
	return desktoplifetime.Owned(e.chats.tabs, func(s *registrysvc.Service) error {
		return s.CloseRegistry(ctx)
	})()
}

func (e chatEnd) CloseResults(context.Context) error {
	return desktoplifetime.Owned(e.chats.results, (*resultrepo.Repo).Close)()
}

func (e chatEnd) CloseJournal(context.Context) error {
	return desktoplifetime.Owned(e.chats.records, (*lifecyclerepo.Repo).Close)()
}

func (e chatEnd) CloseHandoffStore(context.Context) error {
	return desktoplifetime.Owned(e.chats.handoffRepo, (*handoffrepo.Repo).Close)()
}

func (e chatEnd) CloseFreshSession(context.Context) error {
	return desktoplifetime.Owned(*e.fresh, (*freshrepo.Repo).Close)()
}

// computerEnd ends the owners of Computer.
type computerEnd struct {
	computers *computerOwners
}

func (e computerEnd) SealGuide(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.folderGuide, func(s *guidesvc.Service) error {
		return s.CloseGuide(ctx, guidesvc.CloseGuideCommand{SealOnly: true})
	})()
}

func (e computerEnd) CloseGuide(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.folderGuide, func(s *guidesvc.Service) error {
		return s.CloseGuide(ctx, guidesvc.CloseGuideCommand{})
	})()
}

func (e computerEnd) WithdrawLocalCommands(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.shared, func(c *ConnectorParts) error {
		return c.Commands().Withdraw(ctx, identity.ClaudeLocal)
	})()
}

func (e computerEnd) StopLocalConnector(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.claude, func(s *claudesvc.Service) error { return s.StopClaude(ctx) })()
}

func (e computerEnd) CloseConnection(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.connection, func(s *connectioncap.Capability) error { return s.Close(ctx) })()
}

func (e computerEnd) StopSettingsWork(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.settings, func(s *settingscap.Capability) error { return s.StopOwnWork(ctx) })()
}

func (e computerEnd) RetireSettings(context.Context) error {
	return desktoplifetime.Owned(e.computers.settings, (*settingscap.Capability).Retire)()
}

func (e computerEnd) WithdrawPublication(context.Context) error {
	return desktoplifetime.Owned(e.computers.ingress, func(s *ComputerIngress) error {
		_, err := s.root.Withdraw()
		return err
	})()
}

func (e computerEnd) FreezePublication(ctx context.Context) error {
	return e.computers.ingress.freezeForRetirement(ctx)
}

func (e computerEnd) FreezeDelivery(ctx context.Context) error {
	return e.computers.settingsDelivery.FreezeForRetirement(ctx)
}

func (e computerEnd) DrainProcesses(ctx context.Context) error {
	return e.computers.shared.Commands().DrainProcesses(ctx)
}

func (e computerEnd) RetireMutations(context.Context) error {
	return e.computers.mutations.Retire()
}

func (e computerEnd) ShutdownConnector(context.Context) error {
	return desktoplifetime.Owned(e.computers.shared, func(c *ConnectorParts) error {
		return c.Close(e.computers.chatGPT, e.computers.local)
	})()
}

func (e computerEnd) CloseTunnel(ctx context.Context) error {
	return desktoplifetime.Owned(e.computers.desktopTunnel, func(s *tunnelsvc.Service) error {
		return s.CloseTunnel(ctx)
	})()
}

func (e computerEnd) CloseStore(context.Context) error {
	return desktoplifetime.Owned(e.computers.store, (*accessrepo.Repo).Close)()
}

func (e computerEnd) CloseMutationStore(context.Context) error {
	return desktoplifetime.Owned(e.computers.mutationStore, (*mutationrepo.Repo).Close)()
}

// taskEnd ends the handoff of tasks.
type taskEnd struct {
	tasks *taskOwners
}

func (e taskEnd) SettleHandoff(ctx context.Context) error {
	e.tasks.handoff.Settle(ctx)
	return nil
}

func (e taskEnd) RetireHandoff(ctx context.Context) error {
	return e.tasks.handoff.Retire(ctx)
}
