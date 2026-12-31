package container

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/bridge"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/slot"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	routeapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	tunnelclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel"
	continuitypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	probeclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
	routepeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/route"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/profile"
)

// authorityArea wires the one owner of a change of the Computer's authority and
// the one owner of the connector's starts and stops. Each asks the other: a
// change stops the connector, and a start holds the authority.
type authorityArea struct {
	runtime *container
	// directory is the state directory, whose document writer settings is.
	directory string
	// home is the account's, where its Codex keeps a profile.
	home     string
	settings *settings.Capability
	// folders holds what is picked and added, commands the guarded edit.
	folders  *foldercap.Capability
	commands *foldersvc.Service

	// slot is the runtime's.
	slot   *slot.Capability
	tunnel *tunnelcap.Capability
	facts  *host.Capability
	starts *lateStarts
	// reservation is the one holder of a change of the authority.
	reservation *reservation.Capability
	authority   *authoritycap.Capability
	holds       *authority.Service
	// resume is told what a change ended, once it is composed.
	resume *resume.Capability
}

// lateStarts is the start owner as the authority's owner asks it: that one is
// composed first and asks when a change runs.
type lateStarts struct{ *start.Capability }

// lateReservation is the reservation as the owners composed before it ask it.
// Until it is there, a nil one refuses everything.
type lateReservation struct{ *reservation.Capability }

func newAuthority(r *container, directory, home string, area *settings.Capability) *authorityArea {
	return &authorityArea{runtime: r, directory: directory, home: home, settings: area}
}

// compose wires both. Nothing is read, written or started.
func (a *authorityArea) compose() {
	r := a.runtime
	stage := r.launch.lifetime
	// Nothing but the session itself serves the connector in this process.
	session := bridge.New(bridge.Dependencies{Sessions: r.computer().connector.Service, Home: r.computer().connector.Edits(), Publication: r.computer().ingress.root.Acknowledged,
		LifecycleRoot: lifecycle.Root(a.directory), NewID: profile.NewID, Digests: connector.Digest{},
		Unavailable: workspace.Unavailable, WithTimeout: context.WithTimeout, Closes: new(sync.Mutex), State: new(sync.Mutex)})
	a.slot, a.starts = r.computer().slot, &r.computer().starting
	// The folder is known before the desktop names what the client runs in.
	a.tunnel = r.computer().tunnel
	a.tunnel.Place(filepath.Join(a.directory, "secure-mcp-connector"), a.facts)
	a.reservation = reservation.New(reservation.Dependencies{
		Desktop: a.facts, Slot: a.slot, Stops: r.computer().ingress.stopOwner, Starts: a.starts,
		Records: a.settings,
	})
	a.authority = authoritycap.New(authoritycap.Dependencies{
		Observed: func(line string) { _, _ = fmt.Fprintln(os.Stderr, line) },
		Runtime:  func() string { return a.facts.Facts().Runtime() },
		Records:  a.settings, Stops: r.computer().ingress.stopOwner,
		Continuity: r.computer().ingress.continuity, Lifecycle: stage,
		Starts: a.starts, Reservation: a.reservation, Session: session, Ended: func(live bool) { a.resume.Ended(live) },
		Desktop: a.facts, Folders: a.folders, BuildID: r.buildID,
		Codex:     a.settings,
		Slot:      a.slot,
		Commanded: r.connectionCommanded, Now: time.Now, NewID: profile.NewID,
	})
	a.holds = authority.New(authority.Dependencies{Desktop: a.facts, Slot: a.slot, NewID: profile.NewID, AfterFunc: context.AfterFunc})
	a.starts.Capability = start.New(start.Dependencies{
		Records: a.settings, Reservation: a.reservation,
		Slot: a.slot, Stops: r.computer().ingress.stopOwner, Lifecycle: stage, Session: session, Tunnel: a.tunnel, Samples: a.tunnel,
		Keys: r.computer().custody, Desktop: a.facts,
		Recovery: continuitypeer.New(continuity.New(r.chat().contexts)),
		MCP:      connectorMCP(),
		Log:      r.computer().log,
		RowID:    profile.NewID,
		Root:     a.tunnel.Root,
		Held:     tunnelclient.Held,
		Shipped:  func() *tunnel.Executable { return a.facts.Facts().Shipped() }, BuildID: r.buildID, Now: time.Now, NewID: profile.NewID, Wait: systemclock.System{}.Wait,
	})
}

// connectorMCP wires the local server command into the tunnel client.
func connectorMCP() client.TunnelMCP {
	return client.TunnelMCP{Program: tunnelclient.Program(), Command: server.Name}
}

// Tunnel is the connector's tunnel client of one backend with the desktop's use
// cases over it. Its owner is built for the host the desktop names.
func Tunnel() (*tunnelcap.Capability, *tunnelsvc.Service) {
	caller := tunnelcap.New(tunnelcap.Dependencies{Build: tunnelclient.Build, Held: tunnelclient.Held, UnownedAt: tunnelclient.Unowned})
	return caller, tunnelsvc.New(tunnelsvc.Dependencies{Tunnel: caller, Timers: systemclock.System{}})
}

// folderAdmissions is what the folder commands ask around their owner.
func (a *authorityArea) folderAdmissions() folderrpc.Admissions {
	return folderrpc.Admissions{Facts: a.facts.Admissions(a.slot.Busy), Enter: a.facts.EnterEdit}
}

// launchFacts is what this process knows of the desktop as a launch asks it.
func (a *authorityArea) launchFacts() folder.Facts {
	return a.facts.Admissions(a.slot.Busy)()
}

// codexCheck checks a Codex, one that the owner picked or the chosen one.
func codexCheck(directory string) *probe.Service {
	return probe.New(probe.Dependencies{Probe: probeclient.NewCheck(directory)})
}

// codexRoutes approves the one route to the Codex of this account over the
// owners of the settings. It runs nothing until it is asked.
func (a *authorityArea) codexRoutes(commanded func(context.Context, bool)) *route.Service {
	rule := modelPolicy()
	return route.New(route.Dependencies{
		Settings: routepeer.Settings{Contract: routeapi.New(a.settings, a.authority), Closed: func() bool { return a.facts.Facts().Closed }, Commanded: commanded}, Decoder: settingsclient.JSONDecoder{}, Models: policy.Models{Policy: rule},
		Folders: codex.Folders{}, Probe: probeclient.NewRoute(a.directory), Connections: codex.NewRouteConnections(a.directory),
		Home: codex.Home(a.home), Now: time.Now, WithTimeout: context.WithTimeout,
	})
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed.
func newAdmissions() (*host.Capability, *slot.Capability) {
	return host.New(tunnelclient.Bundle(connectorMCP().Program)), slot.New(&sync.Mutex{})
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *container) startConnection(area *authorityArea) error {
	area.facts = r.computer().desktopFacts
	area.compose()
	r.computer().reserving.Capability, r.computer().authority, r.computer().holds = area.reservation, area.authority, area.holds
	r.computer().approved, r.computer().folders, r.computer().folderAdmissions = area.folders, area.commands, area.folderAdmissions()
	booking := area.reservation
	owner := area.starts.Capability
	reopen := resume.New(resume.Dependencies{
		Records: area.settings, Checks: area.settings,
		Connector: owner,
		Folders:   area.authority,
		Desktop:   area.facts, Changed: r.connectionMoved, Authority: booking, Slot: area.slot,
		Timers: systemclock.System{}, BuildID: r.buildID, Now: time.Now,
	})
	area.resume = reopen
	r.computer().connection = connection.New(connection.Dependencies{
		Discovery: area.tunnel, Build: area.facts, Clients: area.settings,
		Health: area.tunnel, Counters: r.computer().connector.Service,
		Records: area.settings, Starts: owner,
		Resume: area.resume, Keys: r.computer().custody,
		Reservation: booking, Slot: area.slot, Folders: area.folders,
		Taken: booking.Changing, Busy: area.slot.Busy,
		Earlier: area.tunnel.Earlier,
		Desktop: area.facts, Timers: systemclock.System{}, BuildID: r.buildID, Now: time.Now,
	})
	r.computer().folderAdmissions.Guide = guide.New(guide.Dependencies{
		Settings: area.settings, Authority: area.authority,
		Folder: area.folders, Connection: r.computer().connection,
		Resume: reopen, BuildID: r.buildID, NewID: profile.NewID,
	})
	// connect: the tunnel's owner asks the connection's.
	r.computer().tunnel.Judge(r.computer().connection)
	r.task().codexRoute = area.codexRoutes(r.computer().connection.Commanded)
	return nil
}
