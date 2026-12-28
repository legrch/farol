package container

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	continuitysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/continuity"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	startsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	servercommand "github.com/legrch/farol/apps/engine/modules/computer/command/server"
	approvalct "github.com/legrch/farol/apps/engine/modules/computer/contracts/approval"
	routect "github.com/legrch/farol/apps/engine/modules/computer/contracts/route"
	auditdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/audit"
	authoritydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	connectiondesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connection"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	folderdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/folder"
	hostdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/host"
	memberdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/lifecycle"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	startdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/start"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/folder"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/settings"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	taskpublication "github.com/legrch/farol/apps/engine/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/publication"
	routepeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/route"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// authorityArea wires the one owner of a change of the Computer's authority and
// the one owner of the connector's starts and stops. Each asks the other: a
// change stops the connector, and a start holds the authority.
type authorityArea struct {
	runtime *nativeRuntime
	// directory is the state directory, whose document writer settings is.
	directory string
	// home is the account's, where its Codex keeps a profile.
	home     string
	settings *settingssvc.Service
	folders  *foldersvc.Service

	// slot is the runtime's.
	slot      *admission.Slot
	tunnel    tunnelsvc.Client
	facts     hostdesktop.Desktop
	starts    *lateStarts
	authority *authoritysvc.Service
	// resume is told what a change ended, once it is composed.
	resume connectiondesktop.Resume
}

// lateStarts is the start owner as the authority's owner asks it: that one is
// composed first and asks when a change runs.
type lateStarts struct{ *startsvc.Service }

func newAuthority(r *nativeRuntime, directory, home string, settings *settingssvc.Service, folders *foldersvc.Service) *authorityArea {
	return &authorityArea{runtime: r, directory: directory, home: home, settings: settings, folders: folders}
}

// compose wires both. Nothing is read, written or started.
func (a *authorityArea) compose() {
	r := a.runtime
	lifecycle := memberdesktop.Owner{Custody: r.launch.lifetime}
	// Nothing but the session itself serves the connector in this process.
	session := &connectordesktop.StartSession{Host: r.connector.Host, Publication: connectordesktop.Acknowledged(r.ingress.root),
		LifecycleRoot: computerAuthority(a.directory), NewID: folderdesktop.NewID}
	a.slot, a.starts = r.slot, &r.starting
	a.tunnel = tunnelsvc.Client{Service: func() *tunnelsvc.Service { return r.tunnel }, Host: a.host,
		// The folder is known before the desktop names what the client runs in.
		Unowned: func() error {
			host, _ := a.host()
			return tunnelinfra.Unowned(host.Root)
		}}
	a.authority = authoritysvc.New(authoritysvc.Dependencies{
		Records: settingssvc.Records{Settings: a.settings}, Stops: r.ingress.stopOwner,
		Continuity: continuitysvc.Transitions{Continuity: r.ingress.continuityOwner}, Lifecycle: lifecycle,
		Connector: startsvc.Connector{Tunnel: a.tunnel, Slot: a.slot, Session: session, Starts: a.starts,
			Ended: func(live bool) { a.resume.Ended(live) }},
		Receipts: r.launch.receipts, Desktop: a.facts, Now: time.Now, NewID: folderdesktop.NewID,
	})
	a.starts.Service = startsvc.New(startsvc.Dependencies{
		Records: startdesktop.Records{Settings: a.settings}, Reservation: startdesktop.Reservation{Authority: a.authority},
		Slot: a.slot, Stops: r.ingress.stopOwner, Lifecycle: lifecycle, Session: session, Tunnel: a.tunnel, Samples: a.tunnel,
		Keys: startdesktop.Keys{Custody: r.custody}, Receipts: r.launch.receipts, Desktop: a.facts,
		MCP: connectorMCP(),
		Log: auditdesktop.NewConnector(r.log.Service, folderdesktop.NewID, time.Now),
		Held: func() bool {
			host, known := a.host()
			return !known || tunnelinfra.Held(host.Root)
		},
		Shipped: a.facts.Shipped, BuildID: r.buildID, Now: time.Now, NewID: folderdesktop.NewID, Wait: systemclock.System{}.Wait,
	})
}

// program is this engine's own executable: the tunnel client's anchor and its
// MCP server are both it.
var program = sync.OnceValues(os.Executable)

// connectorMCP is the MCP server the tunnel client runs. Where the executable
// cannot be told it has no program, and a start refuses it.
func connectorMCP() computerclient.TunnelMCP {
	self, err := program()
	if err != nil {
		self = ""
	}
	return computerclient.TunnelMCP{Program: self, Command: servercommand.Name}
}

// Tunnel is the connector's tunnel client of one backend. Its owner is built
// for the host the desktop names, with this executable as the group's anchor.
func Tunnel() *tunnelsvc.Service {
	return tunnelsvc.New(func(host tunnelsvc.Host, report func(computerclient.TunnelReport)) (computerclient.Tunnel, error) {
		self, err := program()
		if err != nil {
			return nil, err
		}
		owner, err := tunnelinfra.New(tunnelinfra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp,
			Anchor: []string{self, tunnelinfra.AnchorCommand}, Report: report})
		if err != nil {
			return nil, err
		}
		return owner, nil
	}, systemclock.System{})
}

// host is what the tunnel client runs in, false until the desktop named it.
func (a *authorityArea) host() (tunnelsvc.Host, bool) {
	home, temp, named := a.facts.Directories()
	return tunnelsvc.Host{Root: filepath.Join(a.directory, "secure-mcp-connector"), Home: home, Temp: temp}, named
}

// admissions is what the folder commands ask before they change anything.
func (a *authorityArea) admissions() foldersvc.Facts {
	held := a.facts.Facts()
	return foldersvc.Facts{Agent: held.Agent, Closed: held.Closed, Connecting: a.slot.Busy()}
}

// folderAdmissions is what the folder commands ask around their owner. Each
// that changes what is approved holds the one authority.
func (a *authorityArea) folderAdmissions() folderrpc.Admissions {
	return folderrpc.Admissions{Facts: a.admissions,
		Reserve: authoritysvc.Reservation{Authority: a.authority}.HoldChange, Enter: a.facts.EnterEdit}
}

// calls is the desktop route of a change and of the holds that exclude one.
func (a *authorityArea) calls(commanded func(context.Context, bool)) authoritydesktop.Calls {
	return authoritydesktop.Calls{Authority: a.authority, Folders: a.folders, Settings: settingssvc.Changes{Settings: a.settings}, Desktop: a.facts,
		Slot: a.slot, Commanded: commanded, HandedOff: a.runtime.handedOff(), Holds: authoritydesktop.NewHolds(), NewID: folderdesktop.NewID,
		Running: func() bool { return !a.runtime.connector.CommandsEnded(context.Background(), 0) },
		State:   bind.SettingsDocument(settingsrpc.New(a.settings).Shown), Claim: a.runtime.settingsClaim}
}

// codexRoutes approves the one route to the Codex of this account over the
// owners of the settings. It runs nothing until it is asked, and what it runs
// works in folders of its own below the state directory.
func (a *authorityArea) codexRoutes(commanded func(context.Context, bool)) *routesvc.Service {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	work := filepath.Join(a.directory, "codex-route")
	return routesvc.New(routesvc.Dependencies{
		Settings: routepeer.Settings{Contract: routect.New(a.settings, a.authority), Closed: a.facts.Closed, Commanded: commanded}, Decoder: settingsnative.JSONDecoder{}, Models: modelapp.Models{Policy: policy},
		Folders: codexclient.Folders{}, Probe: probe.New(work), Connections: codexclient.NewConnections(work),
		Home: filepath.Join(a.home, ".codex"), Now: time.Now, WithTimeout: context.WithTimeout,
	})
}

// SettingsPublisher publishes the owner's approval at a root, with what one
// publication carries for Task: source derives it from the request's saved facts
// and Computer's projection of the approval published with them.
func SettingsPublisher(held rootinfra.Root, root *publication.Service, source taskpublication.Resolver) settingsdesktop.Publisher {
	identity := held.Identity()
	return settingsdesktop.Publisher{OwnerID: identity.OwnerID, ComputerID: identity.ComputerID, Root: root,
		Select: func(ctx context.Context, in wire.ComputerAuthorityPublishRequest, approval authority.Approval) (any, error) {
			return publicationpeer.Carry(ctx, taskpublication.Joined(source, identity.ProfileID), in.TaskCurrentSettings, approvalct.Project(approval))
		}}
}

func (s *ComputerIngress) publisher() settingsdesktop.Publisher {
	return SettingsPublisher(s.held, s.root, s.taskCurrentSource)
}

// Publish publishes the owner's approval at this root.
func (s *ComputerIngress) Publish(ctx context.Context, operation string, in wire.ComputerAuthorityPublishRequest) (*wire.ComputerAuthorityPublication, error) {
	return s.publisher().Publish(ctx, operation, in)
}

// Deactivate withdraws the owner's authority at this root.
func (s *ComputerIngress) Deactivate(ctx context.Context, operation string) (*wire.ComputerAuthorityDeactivateResponse, error) {
	return s.publisher().Deactivate(ctx, operation)
}
