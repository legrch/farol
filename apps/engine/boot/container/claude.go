package container

import (
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	bridgecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/bridge"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	clauderpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/claude"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	digestclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/digest"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	clauderepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/claude"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	profilerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/profile"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// startLocal runs after the settings writer, mutation ledger and shell are bound.
func (r *container) startLocal(directory string) error {
	owners := r.computer()
	local := owners.local
	pointer, err := clauderepo.New(directory)
	if err != nil {
		return err
	}
	view := grantcap.NewView(complete(grantcap.ViewDeps{
		Store:      accessrepo.NewPublication(func() accessrepo.Held { return owners.store }),
		Projection: owners.projection,
	}))
	root := lifecyclerepo.LocalRoot(directory)
	session := bridgecap.New(complete(bridgecap.Deps{
		Sessions:      local.Service,
		Home:          local.Edits(),
		Publication:   owners.ingress.root,
		LifecycleRoot: root,
		IDs:           profilerepo.Repo{},
		Digests:       digestclient.Client{},
		Deadlines:     systemclock.System{},
		Closes:        new(sync.Mutex),
		State:         new(sync.Mutex),
	}))
	owners.claude = claudesvc.New(complete(claudesvc.Deps{
		Settings:    owners.settings,
		Projection:  owners.projection,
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
		IDs:         profilerepo.Repo{},
	}))
	return owners.claude.FollowClaude(r.lifetime.Context(), claudesvc.FollowClaudeCommand{Background: true})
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
