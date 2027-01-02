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
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	systemclock "github.com/legrch/farol/pkg/clock"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// Close ends this run. The order spans Task, Computer and Chat, and Chat's drain
// capability owns it.
func (r *container) Close() error {
	return desktoplifetime.Owned(r, func(r *container) error { return r.ending().Close() })()
}

// ending names the owners of this run to the drain capability. Each step reads
// its owner when it is called, for owners are made after some steps are named.
func (r *container) ending() *draincap.Capability {
	chats, computers, tasks := r.chat(), r.computer(), r.task()
	shutdown := shutdownRun{
		lifetime:  &r.lifetime,
		computers: computers,
	}
	return draincap.New(draincap.Deps{
		Run:       shutdown,
		Deadlines: systemclock.System{},
		Listener:  shutdown,
		History:   draincap.History{Revoke: func(context.Context) error { chats.historyAuthority.Close(); return nil }},
		Lifetime:  draincap.Lifetime{Cancel: func(context.Context) error { return r.lifetime.Cancel() }},
		Handoff: draincap.Handoff{
			Settle: func(ctx context.Context) error { tasks.handoff.Settle(ctx); return nil },
			Retire: func(ctx context.Context) error { return tasks.handoff.Retire(ctx) },
		},
		Guide: draincap.Guide{
			Seal: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.folderGuide, func(s *guidesvc.Service) error {
					return s.Close(ctx, guidesvc.CloseCommand{SealOnly: true})
				})()
			},
			Close: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.folderGuide, func(s *guidesvc.Service) error {
					return s.Close(ctx, guidesvc.CloseCommand{})
				})()
			},
		},
		Local: draincap.Local{Stop: func(ctx context.Context) error {
			return desktoplifetime.Owned(computers.claude, func(s *claudesvc.Service) error { return s.Stop(ctx, claudesvc.StopCommand{}) })()
		}},
		Connection: draincap.Connection{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(computers.connection, func(s *connectioncap.Capability) error { return s.Close(ctx) })()
		}},
		Settings: draincap.Settings{
			StopOwnWork: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.settings, func(s *settingscap.Capability) error { return s.StopOwnWork(ctx) })()
			},
			Retire: func(context.Context) error {
				return desktoplifetime.Owned(computers.settings, (*settingscap.Capability).Retire)()
			},
		},
		Publication: draincap.Publication{
			Withdraw: func(context.Context) error {
				return desktoplifetime.Owned(computers.ingress, func(s *ComputerIngress) error {
					_, err := s.root.Withdraw()
					return err
				})()
			},
			Freeze: func(ctx context.Context) error { return computers.ingress.freezeForRetirement(ctx) },
		},
		Delivery:  draincap.Delivery{Freeze: func(ctx context.Context) error { return computers.settingsDelivery.FreezeForRetirement(ctx) }},
		Processes: draincap.Processes{Drain: func(ctx context.Context) error { return computers.shared.Commands().DrainProcesses(ctx) }},
		Mutations: draincap.Mutations{Retire: func(context.Context) error { return computers.mutations.Retire() }},
		Connector: draincap.Connector{Shutdown: func(context.Context) error {
			return desktoplifetime.Owned(computers.shared, func(c *ConnectorParts) error {
				return c.Close(computers.chatGPT, computers.local)
			})()
		}},
		Chat: draincap.Chat{
			Freeze: func(ctx context.Context) error {
				return desktoplifetime.Owned(chats.lifecycle, func(s *lifecyclecap.Capability) error { return s.FreezeAdmissions(ctx) })()
			},
			Retire: func(ctx context.Context) (repoport.CleanRetirement, error) { return chats.lifecycle.Retire(ctx) },
		},
		Browser: draincap.Browser{Quiesce: func(context.Context) error { return chats.browser.QuiescePolling() }},
		Contexts: draincap.Contexts{Seal: func(ctx context.Context) error {
			return chats.tabs.SealContexts(ctx, registrysvc.SealContextsCommand{})
		}},
		Tabs: draincap.Tabs{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(chats.tabs, func(s *registrysvc.Service) error {
				return s.Close(ctx, registrysvc.CloseCommand{})
			})()
		}},
		Results: draincap.Results{Close: func(context.Context) error { return desktoplifetime.Owned(chats.results, (*resultrepo.Repo).Close)() }},
		Journal: draincap.Journal{Close: func(context.Context) error {
			return desktoplifetime.Owned(chats.records, (*lifecyclerepo.Repo).Close)()
		}},
		Tunnel: draincap.Tunnel{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(computers.desktopTunnel, func(s *tunnelsvc.Service) error {
				return s.Close(ctx, tunnelsvc.CloseCommand{})
			})()
		}},
		Store: draincap.Store{Close: func(context.Context) error {
			return desktoplifetime.Owned(computers.store, (*accessrepo.Repo).Close)()
		}},
		Claims: draincap.Claims{
			Handoff: func(context.Context) error {
				return desktoplifetime.Owned(chats.handoffRepo, (*handoffrepo.Repo).Close)()
			},
			Session: func(context.Context) error { return desktoplifetime.Owned(r.fresh, (*freshrepo.Repo).Close)() },
			Mutations: func(context.Context) error {
				return desktoplifetime.Owned(computers.mutationStore, (*mutationrepo.Repo).Close)()
			},
		},
		Profile: draincap.Profile{Close: func(context.Context) error { return desktoplifetime.Owned(r.profile, (*profile.Qualified).Close)() }},
	})
}

type shutdownRun struct {
	computers *computerOwners
	lifetime  *desktoplifetime.Lifetime
}

func (s shutdownRun) Close(release func() error) error {
	return s.lifetime.Close(release)
}

func (s shutdownRun) Stopped(closed error) {
	_ = desktoplifetime.Owned(s.computers.shared, func(c *ConnectorParts) error { c.Stopped(closed); return nil })()
}
