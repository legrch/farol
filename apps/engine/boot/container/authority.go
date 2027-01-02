package container

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	chatcontinuitypeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	bridgecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/bridge"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	hostcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	resumecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	slotcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	servercli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	authorityrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/authority"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	hostrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/host"
	tunnelrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/tunnel"
	digestclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/digest"
	holdclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/hold"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	computercontinuitypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/continuity"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	profilerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/profile"
	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	probeclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// authorityArea wires the one owner of a change of the Computer's authority and
// the one owner of the connector's starts and stops. Each asks the other: a
// change stops the connector, and a start holds the authority.
type authorityArea struct {
	runtime *container
	// directory is the state directory, whose document writer settings is.
	directory string
	settings  *settingscap.Capability
	// folders holds what is picked and added, commands the retained edit results.
	folders  *foldercap.Capability
	commands *foldersvc.Service

	// slot is the runtime's.
	slot   *slotcap.Capability
	tunnel *tunnelcap.Capability
	facts  *hostcap.Capability
	starts *lateStarts
	// reservation is the one holder of a change of the authority.
	reservation *reservationcap.Capability
	authority   *authoritycap.Capability
	holds       *authoritysvc.Service
	// resume is told what a change ended, once it is composed.
	resume *resumecap.Capability
}

// lateStarts is the start owner as the authority's owner asks it: that one is
// composed first and asks when a change runs.
type lateStarts struct {
	*startcap.Capability
}

// lateReservation is the reservation as the owners composed before it ask it.
// Until it is there, a nil one refuses everything.
type lateReservation struct {
	*reservationcap.Capability
}

func newAuthority(r *container, directory string, area *settingscap.Capability) *authorityArea {
	return &authorityArea{
		runtime:   r,
		directory: directory,
		settings:  area,
	}
}

// compose wires both. Nothing is read, written or started.
func (a *authorityArea) compose() {
	r := a.runtime
	stage := r.launch.lifetime
	// Nothing but the session itself serves the connector in this process.
	session := bridgecap.New(complete(bridgecap.Deps{
		Sessions:      r.computer().chatGPT.Service,
		Home:          r.computer().chatGPT.Edits(),
		Publication:   r.computer().ingress.root,
		LifecycleRoot: lifecyclerepo.Root(a.directory),
		IDs:           profilerepo.Repo{},
		Digests:       digestclient.Client{},
		Deadlines:     systemclock.System{},
		Closes:        new(sync.Mutex),
		State:         new(sync.Mutex),
	}))
	a.slot, a.starts = r.computer().slot, &r.computer().starting
	// The folder is known before the desktop names what the client runs in.
	a.tunnel = r.computer().tunnel
	a.tunnel.Place(filepath.Join(a.directory, "secure-mcp-connector"), a.facts)
	a.reservation = reservationcap.New(complete(reservationcap.Deps{
		Desktop: a.facts,
		Slot:    a.slot,
		Stops:   r.computer().ingress.stopOwner,
		Starts:  a.starts,
		Records: a.settings,
	}))
	a.authority = authoritycap.New(complete(authoritycap.Deps{
		Observer:    a,
		Runtime:     a.facts,
		Records:     a.settings,
		Stops:       r.computer().ingress.stopOwner,
		Continuity:  r.computer().ingress.continuity,
		Lifecycle:   stage,
		Starts:      a.starts,
		Reservation: a.reservation,
		Session:     session,
		Resume:      a,
		Desktop:     a.facts,
		Folders:     a.folders,
		BuildID:     r.buildID,
		Codex:       a.settings,
		Slot:        a.slot,
		Connection:  r,
		Now:         time.Now,
		IDs:         profilerepo.Repo{},
	}))
	a.holds = authoritysvc.New(complete(authoritysvc.Deps{
		Timers:  holdclient.Client{},
		Desktop: a.facts,
		Slot:    a.slot,
		IDs:     profilerepo.Repo{},
	}))
	a.starts.Capability = startcap.New(complete(startcap.Deps{
		Records:     a.settings,
		Reservation: a.reservation,
		Slot:        a.slot,
		Stops:       r.computer().ingress.stopOwner,
		Lifecycle:   stage,
		Session:     session,
		Tunnel:      a.tunnel,
		Samples:     a.tunnel,
		Keys:        r.computer().custody,
		Desktop:     a.facts,
		Recovery:    computercontinuitypeer.New(chatcontinuitypeer.New(r.chat().contexts)),
		MCP:         connectorMCP(),
		Log:         r.computer().log,
		RowIDs:      profilerepo.Repo{},
		Root:        a.tunnel,
		Lock:        tunnelclient.Factory{},
		Shipped:     a.facts,
		BuildID:     r.buildID,
		Now:         time.Now,
		IDs:         profilerepo.Repo{},
		Waits:       systemclock.System{},
	}))
}

// connectorMCP wires the local server command into the tunnel client.
func connectorMCP() clientport.TunnelMCP {
	return clientport.TunnelMCP{
		Program: tunnelclient.Program(),
		Command: servercli.Name,
	}
}

// Tunnel is the connector's tunnel client of one backend with the desktop's use
// cases over it. Its owner is built for the host the desktop names.
func Tunnel() (*tunnelcap.Capability, *tunnelsvc.Service) {
	caller := tunnelcap.New(complete(tunnelcap.Deps{
		Factory: tunnelclient.Factory{},
	}))
	return caller, tunnelsvc.New(complete(tunnelsvc.Deps{
		Tunnel: caller,
		Timers: systemclock.System{},
	}))
}

// LaunchFacts is what this process knows of the desktop as a launch asks it.
func (a *authorityArea) LaunchFacts() folder.Facts {
	return a.facts.Admissions(a.slot.Busy)()
}

// codexCheck checks a Codex, one that the owner picked or the chosen one.
func codexCheck(directory string) *probesvc.Service {
	return probesvc.New(complete(probesvc.Deps{Probe: probeclient.NewCheck(directory)}))
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed.
func newAdmissions() (*hostcap.Capability, *slotcap.Capability) {
	return hostcap.New(tunnelclient.NewBundle(connectorMCP().Program)), slotcap.New(&sync.Mutex{})
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *container) startConnection(area *authorityArea) error {
	area.facts = r.computer().desktopFacts
	area.compose()
	r.computer().reserving.Capability, r.computer().authority, r.computer().holds = area.reservation, area.authority, area.holds
	r.computer().approved, r.computer().folders = area.folders, area.commands
	booking := area.reservation
	owner := area.starts.Capability
	reopen := resumecap.New(complete(resumecap.Deps{
		Records:    area.settings,
		Checks:     area.settings,
		Connector:  owner,
		Folders:    area.authority,
		Desktop:    area.facts,
		Connection: r,
		Authority:  booking,
		Slot:       area.slot,
		Timers:     systemclock.System{},
		BuildID:    r.buildID,
		Now:        time.Now,
	}))
	area.resume = reopen
	r.computer().connection = connectioncap.New(complete(connectioncap.Deps{
		Discovery:   area.tunnel,
		Build:       area.facts,
		Clients:     area.settings,
		Health:      area.tunnel,
		Counters:    r.computer().chatGPT.Service,
		Records:     area.settings,
		Starts:      owner,
		Resume:      area.resume,
		Keys:        r.computer().custody,
		Reservation: booking,
		Slot:        area.slot,
		Folders:     area.folders,
		Earlier:     area.tunnel,
		Desktop:     area.facts,
		Timers:      systemclock.System{},
		BuildID:     r.buildID,
		Now:         time.Now,
	}))
	r.computer().folderGuide = guidesvc.New(complete(guidesvc.Deps{
		Settings:   area.settings,
		Authority:  area.authority,
		Folder:     area.folders,
		Connection: r.computer().connection,
		Resume:     reopen,
		BuildID:    r.buildID,
		IDs:        profilerepo.Repo{},
	}))
	// connect: the tunnel's owner asks the connection's.
	r.computer().tunnel.Judge(r.computer().connection)
	return nil
}

// AuthorityCalls is the change of the Computer's authority and the holds that exclude
// one, where this launch has their owner. An answer carries what state reads; claim
// spends an effect's operation ID.
func AuthorityCalls(change *authoritycap.Capability, holds *authoritysvc.Service, state func(context.Context) (*computerv1.SettingsState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(registered *connect.Server) { authorityrpc.New(change, holds, state).Register(registered) },
		Procedures: []string{
			computerv1connect.AuthorityServiceChangeAuthorityProcedure,
			computerv1connect.AuthorityServiceHoldAuthorityProcedure,
			computerv1connect.AuthorityServiceReleaseAuthorityProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(change != nil && holds != nil, func() map[string]envelope.Method { return authorityrpc.Methods(opened, claim) })}
		},
	}
}

// FoldersCalls are the owner's folder commands, where this launch has their owner.
// The answer of a command carries what state reads; claim spends an effect's
// operation ID.
func FoldersCalls(approved *foldercap.Capability, folders *foldersvc.Service, state func(context.Context) (*computerv1.SettingsState, error), guided *guidesvc.Service,
	claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(registered *connect.Server) { folderrpc.New(approved, folders, state, guided).Register(registered) },
		Procedures: []string{
			computerv1connect.FolderServiceDiscardProcedure,
			computerv1connect.FolderServicePickProcedure,
			computerv1connect.FolderServiceCheckProcedure,
			computerv1connect.FolderServiceGuideProcedure,
			computerv1connect.FolderServiceObserveGuideProcedure,
			computerv1connect.FolderServiceObserveProcedure,
			computerv1connect.FolderServiceAcknowledgeProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(folders != nil, func() map[string]envelope.Method { return folderrpc.Methods(opened, claim) }),
				envelope.When(guided != nil, func() map[string]envelope.Method { return folderrpc.GuideMethods(opened, claim) }),
			}
		},
	}
}

// HostCalls is the facts the desktop pushes, where this launch has their owner.
func HostCalls(facts *hostcap.Capability) invocation.Group {
	return invocation.Group{
		Register: func(registered *connect.Server) { hostrpc.New(facts).Register(registered) },
		Procedures: []string{
			computerv1connect.HostServicePushProcedure,
			computerv1connect.HostServiceEnterProcedure,
			computerv1connect.HostServiceLeaveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(facts != nil, func() map[string]envelope.Method { return hostrpc.Methods(opened) })}
		},
	}
}

// TunnelCalls is the connector's tunnel client as the desktop reads it. Every serve
// has it, one without a launch too.
func TunnelCalls(conduit *tunnelsvc.Service, checker *tunnelcap.Capability) invocation.Group {
	return invocation.Group{
		Register: func(registered *connect.Server) { tunnelrpc.New(conduit, checker).Register(registered) },
		Procedures: []string{
			computerv1connect.TunnelServiceProbeProcedure,
			computerv1connect.TunnelServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{tunnelrpc.Methods(opened)}
		},
	}
}

func (a *authorityArea) Ended(live bool) {
	a.resume.Ended(live)
}

func (r *lateReservation) HoldPublication(ctx context.Context) *capabilityport.HoldPublicationResult {
	release, refused := r.Capability.HoldPublication(ctx)
	return &capabilityport.HoldPublicationResult{
		Release: release,
		Refused: refused,
	}
}

func (a *authorityArea) Observed(line string) {
	_, _ = fmt.Fprintln(os.Stderr, line)
}
