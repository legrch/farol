package container

import (
	"context"
	"sync"

	"connectrpc.com/connect/v2"
	bridgecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/bridge"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	clauderpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/claude"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	clauderepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/claude"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/rpc"
)

// startLocal runs after the settings writer, mutation ledger and shell are bound.
func (r *container) startLocal(directory string) error {
	owners := r.computer()
	local := owners.local
	pointer, err := clauderepo.New(directory)
	if err != nil {
		return err
	}
	view, err := grantcap.NewView(grantcap.ViewDeps{
		Store:      accessrepo.NewPublication(func() accessrepo.Held { return owners.store }),
		Projection: owners.settings,
	})
	if err != nil {
		return err
	}
	root := lifecyclerepo.LocalRoot(directory)
	session := bridgecap.New(bridgecap.Deps{
		Sessions:      local.Service,
		Home:          local.Edits(),
		Publication:   owners.ingress.root.Acknowledged,
		LifecycleRoot: root,
		NewID:         profile.NewID,
		Digests:       connectorclient.Digest{},
		Unavailable:   workspace.Unavailable,
		WithTimeout:   context.WithTimeout,
		Closes:        new(sync.Mutex),
		State:         new(sync.Mutex),
	})
	owners.claude = claudesvc.New(claudesvc.Deps{
		Settings:    owners.settings,
		Publication: owners.ingress.root,
		View:        view,
		Session:     session,
		Lifecycle:   r.launch.local,
		Commands:    owners.shared.Commands(),
		Pointer:     pointer,
		Entry:       connectorclient.Entry{Timers: systemclock.System{}},
		Timers:      systemclock.System{},
		Root:        root,
		BuildID:     r.buildID,
		NewID:       profile.NewID,
	})
	return owners.claude.Follow(r.lifetime.Context(), claudesvc.FollowCommand{Background: true})
}

func localCalls(service *claudesvc.Service) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { clauderpc.New(service).Register(server) },
		Procedures: []string{computerv1connect.ClaudeServiceObserveProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(service != nil, func() map[string]envelope.Method { return clauderpc.Methods(opened) })}
		},
	}
}
