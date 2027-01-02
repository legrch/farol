package container

import (
	"context"
	"sync/atomic"
	"time"

	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	claudecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claude"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	custodycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	deliverycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	hostcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	operationscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	ownercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/owner"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	stopcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	claudesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/claude"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	computerlaunchcli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	bootclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/boot"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	policyclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/policy"
	shellclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/shell"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	tasklaunchcli "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/socket"
)

// lateSettings connects the ChatGPT slot to the writer after the log is ready.
type lateSettings struct {
	*settingscap.Capability
}

// computerOwners are the owners of Computer.
type computerOwners struct {
	store                    *accessrepo.Repo
	ingress                  *ComputerIngress
	shared                   *ConnectorParts
	chatGPT                  *Connector
	local                    *Connector
	claude                   *claudesvc.Service
	projection               *claudecap.Capability // what the local Claude may do
	slotSettings             lateSettings
	mutations                *ownercap.Capability
	settingsDelivery         *deliverycap.Capability
	settings                 *settingscap.Capability
	settingsClaim            func(string) error // of the document's own set, which outlives the root's
	custody                  *custodycap.Capability
	approved                 *foldercap.Capability
	folders                  *foldersvc.Service
	folderGuide              *guidesvc.Service
	tunnel                   *tunnelcap.Capability
	desktopTunnel            *tunnelsvc.Service // the desktop's use cases over tunnel
	mutationStore            *mutationrepo.Repo
	historicalProcessUnknown bool
	support                  func() *evidencerpc.Server // the support report over the connector's log
	connectionOwners
}

func (c *computerOwners) Interrupted() bool {
	return c.historicalProcessUnknown
}

// computer is Computer's owners.
func (r *container) computer() *computerOwners {
	return &r.computers
}

// connectionOwners are the owners of the connection's life and of the
// authority, with their desktop routes.
type connectionOwners struct {
	// desktopFacts is what only the desktop knows, as it last pushed it.
	desktopFacts *hostcap.Capability
	// slot is the connector's one task: a start, a stop for a change and every
	// check claim this one.
	slot *slotcap.Capability
	// reserving and starting are the owners of the authority and of the starts as
	// the owner of the key asks them. That one is composed first and asks when a
	// key changes.
	reserving  lateReservation
	authority  *authoritycap.Capability
	holds      *authoritysvc.Service
	starting   lateStarts
	connection *connectioncap.Capability
	// log is the operations log of this backend.
	log *operationscap.Capability
}

func newComputer(lifetime context.Context, stores *storageArea) *computerArea {
	return &computerArea{
		lifetime: lifetime,
		buildID:  stores.buildID,
		launch:   stores.launch,
		peer:     stores.peer(),
		stores:   stores,
		owned:    stores.owned,
	}
}

func (a *computerArea) settings() *settingsArea {
	return &settingsArea{
		lifetime:  a.lifetime,
		launch:    a.launch,
		peer:      a.peer,
		stores:    a.stores,
		computers: a,
		owned:     a.owned,
	}
}

// The owners below the connection are composed before it and tell it what moved,
// so each word finds it when it is spoken.
func (r *container) Moved() {
	r.computer().connection.Moved()
}

func (r *container) Commanded(ctx context.Context, params capabilityport.CommandedParams) {
	r.computer().connection.Commanded(ctx, params.Answered)
}

// computerArea wires one backend's Computer: its file policies, ingress,
// connector and the Stop owner.
type computerArea struct {
	lifetime context.Context
	buildID  string
	launch   computerlaunchcli.Launch[*tasklaunchcli.Read, *shellclient.Config]
	peer     wire.Context
	stores   *storageArea
	owned    *container
	// files is set by the step that reads the file policies.
	files *policyclient.Client

	ingresses  assembly.Lazy[*ComputerIngress]
	connectors assembly.Lazy[*Connector]
	stops      assembly.Once[*stopcap.Capability]
}

// readPolicies reads the file policies over HOME and the running image; the
// Computer root is protected from them.
func (a *computerArea) readPolicies() (*policyclient.Client, error) {
	computer := a.stores.computer
	return policyclient.New(a.launch.Home, filesystemclient.ProtectedRoot(computer.Path, computer.Device, computer.Inode))
}

// ingress is the root's ingress over the opened Store and the started Chat.
func (a *computerArea) ingress() (*ComputerIngress, error) {
	return a.ingresses.Get(func() (*ComputerIngress, error) {
		return newComputerIngress(a.owned.computer().store, a.owned.chat().lifecycle, a.files, a.peer, a.launch.OwnerID, a.launch.ComputerID)
	})
}

// connector opens one backend log and binds each client to its own journal.
func (a *computerArea) connector() (*Connector, error) {
	return a.connectors.Get(func() (*Connector, error) {
		owners := a.owned.computer()
		grants := grantcap.Deps{
			Store:     accessrepo.NewPublication(func() accessrepo.Held { return owners.store }),
			ProfileID: a.launch.Profile.ProfileID,
			Clock:     accessrepo.Clock{},
		}
		journal, err := grantcap.New(complete(grants))
		if err != nil {
			return nil, err
		}
		launch := a.owned.launch
		dial, err := DialConnector(ConnectorMembers(launch.root, launch.fence))
		if err != nil {
			return nil, err
		}
		shared := owners.ingress.connectorParts(a.lifetime, a.buildID, accessrepo.Clock{})
		owners.log = a.stores.operationsLog(shared.Backend(), shared.Commands())
		owners.support = owners.supportOver(owners.log.Log)
		shared.Log, err = auditrpc.Open(owners.log)
		if err != nil {
			shared.Log.Owner = owners.log
			_ = shared.Close(nil)
			return nil, err
		}
		// Nothing is published for a local Claude until Settings refreshes it.
		owners.projection = claudecap.New(complete(claudecap.Deps{
			Owner:   a.launch.OwnerID,
			BuildID: a.buildID,
			Store:   heldStore(owners.ingress.held),
			Pointer: &atomic.Pointer[claudecap.Choices]{},
		}))
		// The empty writer stands for the confirmations while Settings starts.
		owners.slotSettings.Capability = &settingscap.Capability{}
		deps := SlotDeps(identity.ChatGPT, journal, nil, &owners.slotSettings, owners.store, owners.store, dial)
		link, err := NewConnectorSlot(shared, deps)
		if err != nil {
			_ = shared.Close(nil)
			return nil, err
		}
		owners.local, err = NewLocalConnector(shared, ConnectorMembers(launch.local, launch.fence), grants, owners.projection, owners.store)
		if err != nil {
			_ = shared.Close(link)
			return nil, err
		}
		owners.shared = shared
		return link, nil
	})
}

// NewLocalConnector narrows the local journal and publication to the same Settings choice.
func NewLocalConnector(shared *ConnectorParts, members socket.Sessions, grants grantcap.Deps, projection capabilityport.ApprovalProjection, restriction repoport.StopRestriction) (*Connector, error) {
	dial, err := DialConnector(members)
	if err != nil {
		return nil, err
	}
	view := grantcap.NewView(complete(grantcap.ViewDeps{
		Store:      grants.Store,
		Projection: projection,
	}))
	grants.Store = view
	journal, err := grantcap.New(complete(grants))
	if err != nil {
		return nil, err
	}
	return NewConnectorSlot(shared, SlotDeps(identity.ClaudeLocal, journal, projection,
		sessioncap.NoConfirmations{}, sessioncap.NoOriginalStop{}, restriction, dial))
}

// stopOwner is the root-selected Go owner over the native boot reader. No
// renderer can construct a Stop admission; an unqualified empty host lifetime
// fails closed.
func (a *computerArea) stopOwner() *stopcap.Capability {
	return a.stops.Get(func() *stopcap.Capability {
		return stopcap.New(
			a.owned.computer().store, bootclient.New(), a.owned.computer().chatGPT.Service,
			stopcap.Scope{
				ProfileID:         a.launch.Profile.ProfileID,
				OwnerID:           a.launch.OwnerID,
				ComputerID:        a.launch.ComputerID,
				BackendGeneration: a.peer.BackendGeneration,
				HostLifetimeID:    a.launch.HostLifetimeID,
			},
		)
	})
}

func (c *computerOwners) UnsettledWrites() map[string]time.Time {
	return c.mutationStore.UnsettledWrites()
}
