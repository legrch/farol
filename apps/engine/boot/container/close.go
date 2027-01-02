package container

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/drain"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/fresh"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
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
func (r *container) ending() *drain.Capability {
	chats, computers, tasks := r.chat(), r.computer(), r.task()
	return drain.New(drain.Deps{
		Once:        func(release func() error) error { return r.lifetime.Close(release) },
		WithTimeout: context.WithTimeout,
		Stopped: func(closed error) {
			_ = desktoplifetime.Owned(computers.shared, func(c *ConnectorParts) error { c.Stopped(closed); return nil })()
		},
		History:  drain.History{Revoke: func(context.Context) error { chats.historyAuthority.Close(); return nil }},
		Lifetime: drain.Lifetime{Cancel: func(context.Context) error { return r.lifetime.Cancel() }},
		Handoff: drain.Handoff{
			Settle: func(ctx context.Context) error { tasks.handoff.Settle(ctx); return nil },
			Retire: func(ctx context.Context) error { return tasks.handoff.Retire(ctx) },
		},
		Guide: drain.Guide{
			Seal: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.folderGuide, func(s *guide.Service) error {
					_, err := s.Close(ctx, guide.CloseCommand{SealOnly: true})
					return err
				})()
			},
			Close: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.folderGuide, func(s *guide.Service) error {
					_, err := s.Close(ctx, guide.CloseCommand{})
					return err
				})()
			},
		},
		Connection: drain.Connection{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(computers.connection, func(s *connection.Capability) error { return s.Close(ctx) })()
		}},
		Settings: drain.Settings{
			StopOwnWork: func(ctx context.Context) error {
				return desktoplifetime.Owned(computers.settings, func(s *settings.Capability) error { return s.StopOwnWork(ctx) })()
			},
			Retire: func(context.Context) error {
				return desktoplifetime.Owned(computers.settings, (*settings.Capability).Retire)()
			},
		},
		Publication: drain.Publication{
			Withdraw: func(context.Context) error {
				return desktoplifetime.Owned(computers.ingress, func(s *ComputerIngress) error {
					_, err := s.root.Withdraw()
					return err
				})()
			},
			Freeze: func(ctx context.Context) error { return computers.ingress.freezeForRetirement(ctx) },
		},
		Delivery:  drain.Delivery{Freeze: func(ctx context.Context) error { return computers.settingsDelivery.FreezeForRetirement(ctx) }},
		Processes: drain.Processes{Drain: func(ctx context.Context) error { return computers.shared.Commands().DrainProcesses(ctx) }},
		Mutations: drain.Mutations{Retire: func(context.Context) error { return computers.mutations.Retire() }},
		Connector: drain.Connector{Shutdown: func(context.Context) error {
			return desktoplifetime.Owned(computers.shared, func(c *ConnectorParts) error {
				return c.Close(computers.chatGPT, computers.local)
			})()
		}},
		Chat: drain.Chat{
			Freeze: func(ctx context.Context) error {
				return desktoplifetime.Owned(chats.lifecycle, func(s *lifecycle.Capability) error { return s.FreezeAdmissions(ctx) })()
			},
			Retire: func(ctx context.Context) (repo.CleanRetirement, error) { return chats.lifecycle.Retire(ctx) },
		},
		Browser: drain.Browser{Quiesce: func(context.Context) error { return chats.browser.QuiescePolling() }},
		Contexts: drain.Contexts{Seal: func(ctx context.Context) error {
			_, err := chats.tabs.SealContexts(ctx, registry.SealContextsCommand{})
			return err
		}},
		Tabs: drain.Tabs{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(chats.tabs, func(s *registry.Service) error {
				_, err := s.Close(ctx, registry.CloseCommand{})
				return err
			})()
		}},
		Results: drain.Results{Close: func(context.Context) error { return desktoplifetime.Owned(chats.results, (*result.Repo).Close)() }},
		Journal: drain.Journal{Close: func(context.Context) error {
			return desktoplifetime.Owned(chats.records, (*lifecyclerepo.Repo).Close)()
		}},
		Tunnel: drain.Tunnel{Close: func(ctx context.Context) error {
			return desktoplifetime.Owned(computers.desktopTunnel, func(s *tunnel.Service) error {
				_, err := s.Close(ctx, tunnel.CloseCommand{})
				return err
			})()
		}},
		Store: drain.Store{Close: func(context.Context) error {
			return desktoplifetime.Owned(computers.store, (*access.Repo).Close)()
		}},
		Claims: drain.Claims{
			Handoff: func(context.Context) error {
				return desktoplifetime.Owned(chats.handoffRepo, (*handoff.Repo).Close)()
			},
			Session: func(context.Context) error { return desktoplifetime.Owned(r.fresh, (*fresh.Repo).Close)() },
			Mutations: func(context.Context) error {
				return desktoplifetime.Owned(computers.mutationStore, (*mutation.Repo).Close)()
			},
		},
		Profile: drain.Profile{Close: func(context.Context) error { return desktoplifetime.Owned(r.profile, (*profile.Qualified).Close)() }},
	})
}
