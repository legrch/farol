package container

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/launch"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/rpc"
)

// OpenProfile composes the lifetime of the selected profile's already qualified
// fixed Task child, and opens its clients from the composition that holds the
// grant's check. It never creates a missing profile child or restores active
// admissions. Physical storage qualification/exclusive old-writer handoff are
// separate gates.
func OpenProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress, clients *codex.ProfileClients) (capability.Profile, error) {
	turns, err := turn.New(provider.NewProgress, budget.New(time.Now, context.WithDeadline))
	if err != nil {
		return nil, err
	}
	journal, err := child.Open(parent.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID), peer.ProfileId, qualified, taskrepo.OpenSelected)
	if err != nil {
		return nil, err
	}
	opened, err := profilecap.New(profilecap.Deps{OwnerID: owner, ProfileID: peer.ProfileId, BackendGeneration: peer.BackendGeneration,
		Bound: func() bool { return parent.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID) },
		Journal: &admission.Profile{Journal: journal, Retire: journal.Close,
			NewStanding: func() client.AdmissionStanding { return &atomic.Pointer[task.Standing]{} }}, Clients: clients, Turns: turns,
		Gate: &sync.Mutex{}, Closed: &atomic.Bool{},
		NewFlag: func() client.ProfileFlag { return &atomic.Bool{} },
		Missing: child.Missing})
	if err != nil {
		return nil, errors.Join(err, journal.Close())
	}
	return opened, nil
}

// taskPublication is Task's view of a root's publication; a missing root has
// none.
func taskPublication(published *publication.Server) publicationpeer.Client {
	return publicationpeer.New(published, envelope.ValidID)
}

// LaunchCalls is what the desktop asks of the launch root, where this launch has one.
func LaunchCalls(lifetime *lifecycle.Capability, gate *fence.Capability) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { launch.New(lifetime, gate).Register(server) },
		Procedures: []string{
			computerv1connect.LaunchServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{launch.Methods(opened)}
		},
	}
}

// MemberCalls opens the membership of one connection on a registry of its own, which
// lives as long as the connection.
func MemberCalls(membership lifecyclerpc.Membership) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { lifecyclerpc.New(membership).Register(server) },
		Procedures: []string{
			computerv1connect.MemberServiceJoinProcedure,
			computerv1connect.MemberServiceLeaveProcedure,
			computerv1connect.MemberServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{lifecyclerpc.Methods(opened)}
		},
	})
}
