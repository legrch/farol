package container

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	contextct "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/continuity"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	connectioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	hostcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	reservationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/reservation"
	resumecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/resume"
	startcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/start"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	rules "github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	servercommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	routect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	recoverypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/continuity"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	routepeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/route"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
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
	settings *settingssvc.Service
	// folders holds what is picked and added, commands the guarded edit.
	folders  *foldercap.Capability
	commands *foldersvc.Service

	// slot is the runtime's.
	slot   *admission.Slot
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
type lateStarts struct{ *startcap.Capability }

// lateReservation is the reservation as the owners composed before it ask it.
// Until it is there, a nil one refuses everything.
type lateReservation struct{ *reservationcap.Capability }

func newAuthority(r *container, directory, home string, settings *settingssvc.Service) *authorityArea {
	return &authorityArea{runtime: r, directory: directory, home: home, settings: settings}
}

// compose wires both. Nothing is read, written or started.
func (a *authorityArea) compose() {
	r := a.runtime
	lifecycle := r.launch.lifetime
	// Nothing but the session itself serves the connector in this process.
	session := &sessionsvc.Starts{Sessions: r.computer().connector.Service, Home: r.computer().connector.Edits(), Publication: publication.Borrow(r.computer().ingress.root).Acknowledged,
		LifecycleRoot: computerAuthority(a.directory), NewID: profile.NewID, Digests: connectorinfra.Digest{},
		Unavailable: workspacedomain.Unavailable, WithTimeout: context.WithTimeout, Closes: new(sync.Mutex), State: new(sync.Mutex)}
	a.slot, a.starts = r.computer().slot, &r.computer().starting
	// The folder is known before the desktop names what the client runs in.
	a.tunnel = r.computer().tunnel
	a.tunnel.Place(filepath.Join(a.directory, "secure-mcp-connector"), a.facts)
	a.reservation = reservationcap.New(reservationcap.Dependencies{
		Desktop: a.facts, Slot: a.slot, Stops: r.computer().ingress.stopOwner, Starts: a.starts,
		Records: settingssvc.Authorities{Settings: a.settings},
	})
	a.authority = authoritycap.New(authoritycap.Dependencies{
		Observed: func(line string) { _, _ = fmt.Fprintln(os.Stderr, line) },
		Runtime:  func() string { return a.facts.Facts().Runtime() },
		Records:  settingssvc.Authorities{Settings: a.settings}, Stops: r.computer().ingress.stopOwner,
		Continuity: r.computer().ingress.continuity, Lifecycle: lifecycle,
		Starts: a.starts, Reservation: a.reservation, Session: session, Ended: func(live bool) { a.resume.Ended(live) },
		Desktop: a.facts, Changes: settingssvc.Changes{Settings: a.settings}, Folders: a.folders,
		Codex:     settingssvc.Codexes{Settings: a.settings},
		Slot:      a.slot,
		Commanded: r.connectionCommanded, Now: time.Now, NewID: profile.NewID,
	})
	a.holds = authoritysvc.New(authoritysvc.Dependencies{Desktop: a.facts, Slot: a.slot, NewID: profile.NewID, AfterFunc: context.AfterFunc})
	a.starts.Capability = startcap.New(startcap.Dependencies{
		Records: settingssvc.Starts{Settings: a.settings}, Reservation: a.reservation,
		Slot: a.slot, Stops: r.computer().ingress.stopOwner, Lifecycle: lifecycle, Session: session, Tunnel: a.tunnel, Samples: a.tunnel,
		Keys: custodysvc.Keys{Custody: r.computer().custody}, Desktop: a.facts,
		Recovery: recoverypeer.New(contextct.New(r.chat().contexts)),
		MCP:      connectorMCP(),
		Log:      r.computer().log,
		RowID:    profile.NewID,
		Root:     a.tunnel.Root,
		Held:     tunnelinfra.Held,
		Shipped:  func() *tunnel.Executable { return a.facts.Facts().Shipped() }, BuildID: r.buildID, Now: time.Now, NewID: profile.NewID, Wait: systemclock.System{}.Wait,
	})
}

// connectorMCP wires the local server command into the tunnel client.
func connectorMCP() computerclient.TunnelMCP {
	return computerclient.TunnelMCP{Program: tunnelinfra.Program(), Command: servercommand.Name}
}

// Tunnel is the connector's tunnel client of one backend with the desktop's use
// cases over it. Its owner is built for the host the desktop names, with this
// executable as the group's anchor.
func Tunnel() (*tunnelcap.Capability, *tunnelsvc.Service) {
	client := tunnelcap.New(tunnelcap.Dependencies{Build: func(host tunnel.Host, report func(tunnel.Report)) (computerclient.Tunnel, error) {
		self, err := tunnelinfra.Executable()
		if err != nil {
			return nil, err
		}
		owner, err := tunnelinfra.New(tunnelinfra.Config{Root: host.Root, Home: host.Home, Temp: host.Temp,
			Anchor: []string{self, tunnelinfra.AnchorCommand}, Report: report})
		if err != nil {
			return nil, err
		}
		return owner, nil
	}, Held: tunnelinfra.Held, UnownedAt: tunnelinfra.Unowned})
	return client, tunnelsvc.New(tunnelsvc.Dependencies{Tunnel: client, Timers: systemclock.System{}})
}

// folderAdmissions is what the folder commands ask around their owner.
func (a *authorityArea) folderAdmissions() folderrpc.Admissions {
	return folderrpc.Admissions{Facts: admissions(a.facts.Facts, a.slot.Busy), Enter: a.facts.EnterEdit}
}

// admissions samples the desktop before the connector reservation.
func admissions(facts func() host.Facts, busy func() bool) func() rules.Facts {
	return func() rules.Facts {
		held := facts()
		return rules.Facts{Closed: held.Closed, Connecting: busy()}
	}
}

// launchFacts is what this process knows of the desktop as a launch asks it.
func (a *authorityArea) launchFacts() rules.Facts { return admissions(a.facts.Facts, a.slot.Busy)() }

// codexCheck checks a Codex, one that the owner picked or the chosen one, in
// folders of its own below the folder of the state directory that the desktop's own
// check used, so that what that one left is swept too.
func codexCheck(directory string) *probesvc.Service {
	return probesvc.New(probesvc.Dependencies{Probe: probe.New(filepath.Join(directory, "codex-host-probe"))})
}

// codexRoutes approves the one route to the Codex of this account over the
// owners of the settings. It runs nothing until it is asked, and what it runs
// works in folders of its own below the state directory.
func (a *authorityArea) codexRoutes(commanded func(context.Context, bool)) *routesvc.Service {
	policy := modelPolicy()
	work := filepath.Join(a.directory, "codex-route")
	return routesvc.New(routesvc.Dependencies{
		Settings: routepeer.Settings{Contract: routect.New(a.settings, a.authority), Closed: func() bool { return a.facts.Facts().Closed }, Commanded: commanded}, Decoder: settingsnative.JSONDecoder{}, Models: modelapp.Models{Policy: policy},
		Folders: codexclient.Folders{}, Probe: probe.New(work), Connections: codexclient.NewConnections(work),
		Home: filepath.Join(a.home, ".codex"), Now: time.Now, WithTimeout: context.WithTimeout,
	})
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed.
func newAdmissions() (*hostcap.Capability, *admission.Slot) {
	return hostcap.New(tunnelinfra.Bundle(connectorMCP().Program)), new(admission.Slot)
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *container) startConnection(area *authorityArea) error {
	area.facts = r.computer().desktopFacts
	area.compose()
	r.computer().reserving.Capability, r.computer().authority, r.computer().holds = area.reservation, area.authority, area.holds
	r.computer().approved, r.computer().folders, r.computer().folderAdmissions = area.folders, area.commands, area.folderAdmissions()
	reservation := area.reservation
	owner := area.starts.Capability
	resume := resumecap.New(resumecap.Dependencies{
		Records: settingssvc.Resumes{Settings: area.settings, Now: time.Now}, Checks: settingssvc.Folders{Settings: area.settings},
		Connector: owner,
		Folders:   area.authority,
		Desktop:   area.facts, Changed: r.connectionMoved, Authority: reservation, Slot: area.slot,
		Timers: systemclock.System{}, BuildID: r.buildID,
	})
	area.resume = resume
	r.computer().connection = connectioncap.New(connectioncap.Dependencies{
		Discovery: area.tunnel, Build: area.facts, Clients: settingssvc.Starts{Settings: area.settings},
		Health: area.tunnel, Counters: sessionsvc.Counters{Sessions: r.computer().connector.Service},
		Records: settingssvc.Starts{Settings: area.settings}, Starts: owner,
		Resume: area.resume, Keys: custodysvc.Connection{Custody: r.computer().custody},
		Reservation: reservation, Slot: area.slot, Folders: area.folders,
		Taken: reservation.Changing, Busy: area.slot.Busy,
		Earlier: area.tunnel.Earlier,
		Desktop: area.facts, Timers: systemclock.System{}, BuildID: r.buildID, Now: time.Now,
	})
	r.computer().folderAdmissions.Guide = guidesvc.New(guidesvc.Dependencies{
		Settings: settingssvc.NewGuide(area.settings), Authority: area.authority,
		Folder: area.folders, Connection: r.computer().connection,
		Resume: resume, BuildID: r.buildID, NewID: profile.NewID,
	})
	// connect: the tunnel's owner asks the connection's.
	r.computer().tunnel.Judge(r.computer().connection)
	r.task().codexRoute = area.codexRoutes(r.computer().connection.Commanded)
	return nil
}
