package container

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	fencecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	computerpublicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	launchrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/launch"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	budgetcap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	profilecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/profile"
	turncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	profileclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/profile"
	providerclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	parentpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/parent"
	taskpublicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	childrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/child"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/profile"
)

// OpenProfile composes the lifetime of the selected profile's already qualified
// fixed Task child, and opens its clients from the composition that holds the
// grant's check. It never creates a missing profile child or restores active
// admissions. Physical storage qualification/exclusive old-writer handoff are
// separate gates.
func OpenProfile(qualified *profile.Qualified, peer wire.Context, owner string, chat *ChatIngress, clients *codexclient.ProfileClients) (capabilityport.Profile, error) {
	turns, err := turncap.New(providerclient.Client{}, budgetcap.New(time.Now, systemclock.System{}))
	if err != nil {
		return nil, err
	}
	journal, err := childrepo.Open(parentpeer.Bound(peer, owner, chat, envelope.ValidateValue, envelope.ValidID), peer.ProfileId, qualified, taskrepo.OpenSelected)
	if err != nil {
		return nil, err
	}
	opened, err := profilecap.New(profilecap.Deps{
		OwnerID:           owner,
		ProfileID:         peer.ProfileId,
		BackendGeneration: peer.BackendGeneration,
		Parent:            parentpeer.New(peer, owner, chat, envelope.ValidateValue, envelope.ValidID),
		Journal: &admissioncap.Profile{
			Journal:   journal,
			Standings: taskrepo.Standings{},
		},
		Clients: clients,
		Turns:   turns,
		Gate:    &sync.Mutex{},
		Closed:  &atomic.Bool{},
		Flags:   profileclient.New(),
	})
	if err != nil {
		return nil, errors.Join(err, journal.Close())
	}
	return opened, nil
}

// profileOpener opens the run's profile with what composition selected for it.
// The peer and the owner of the chat are read as the profile is opened.
type profileOpener struct {
	qualified *profile.Qualified
	chat      *ChatIngress
	clients   *codexclient.ProfileClients
}

func (o profileOpener) Open() (capabilityport.Profile, error) {
	return OpenProfile(o.qualified, o.chat.Peer(), o.chat.Owner(), o.chat, o.clients)
}

// taskPublication is Task's view of a root's publication; a missing root has
// none.
func taskPublication(published *computerpublicationpeer.Server) taskpublicationpeer.Client {
	return taskpublicationpeer.New(published, envelope.ValidID)
}

// LaunchCalls is what the desktop asks of the launch root, where this launch has one.
func LaunchCalls(lifetime *lifecyclecap.Capability, gate *fencecap.Capability) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { launchrpc.New(lifetime, gate).Register(server) },
		Procedures: []string{
			computerv1connect.LaunchServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{launchrpc.Methods(opened)}
		},
	}
}

// MemberCalls opens the membership of one connection on a registry of its own, which
// lives as long as the connection.
func MemberCalls(membership *lifecyclerpc.Server) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { membership.Register(server) },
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
