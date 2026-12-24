package container

import (
	"context"
	"time"

	connectionsvc "github.com/legrch/farol/modules/computer/app/services/connection"
	hostservice "github.com/legrch/farol/modules/computer/app/services/host"
	resumesvc "github.com/legrch/farol/modules/computer/app/services/resume"
	auditdesktop "github.com/legrch/farol/modules/computer/desktop/audit"
	authoritydesktop "github.com/legrch/farol/modules/computer/desktop/authority"
	connectiondesktop "github.com/legrch/farol/modules/computer/desktop/connection"
	folderdesktop "github.com/legrch/farol/modules/computer/desktop/folder"
	hostdesktop "github.com/legrch/farol/modules/computer/desktop/host"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	resumedesktop "github.com/legrch/farol/modules/computer/desktop/resume"
	startdesktop "github.com/legrch/farol/modules/computer/desktop/start"
	tunneldesktop "github.com/legrch/farol/modules/computer/desktop/tunnel"
	"github.com/legrch/farol/modules/computer/infra/admission"
	"github.com/legrch/farol/modules/computer/infra/peer/image"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	tunnelinfra "github.com/legrch/farol/modules/computer/infra/tunnel"
	imagect "github.com/legrch/farol/modules/release/contracts/image"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

// connectionOwners are the owners of the connection's life and of the
// authority, with their desktop routes. A launch without a state directory has
// the facts alone.
type connectionOwners struct {
	// desktopFacts is what only the desktop knows, as it last pushed it.
	desktopFacts *hostservice.Service
	// slot is the connector's one task: a start, a stop for a change and every
	// check claim this one.
	slot *admission.Slot
	// reserving and starting are the owners of the authority and of the starts as
	// the owner of the key asks them. That one is composed first and asks when a
	// key changes.
	reserving  authoritydesktop.Reservation
	starting   lateStarts
	connection *connectionsvc.Service
	authority  authoritydesktop.Calls
	connecting connectiondesktop.Calls
	// log is the operations log of this backend.
	log auditdesktop.Log
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed. An app that runs from a
// private copy of the installed image has the copy rechecked over images before
// each start.
func newAdmissions(images *imagect.Contract) (*hostservice.Service, *admission.Slot) {
	return hostservice.New(hostservice.Dependencies{Image: image.New(images)}), new(admission.Slot)
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *nativeRuntime) startConnection(area *authorityArea) {
	area.facts = hostdesktop.Desktop{Owner: r.desktopFacts, Notify: r.connectionMoved}
	area.compose()
	r.reserving.Authority, r.folders = area.authority, area.route()
	r.ingress.checkOwner.Holds(r.slot, systemclock.System{})
	reservation, slot := startdesktop.Reservation{Authority: area.authority}, resumedesktop.Slot{Owner: area.slot}
	owner := area.starts.Service
	resume := resumesvc.New(resumesvc.Dependencies{
		Records: resumedesktop.Records{Settings: area.settings, Now: time.Now}, Checks: folderdesktop.Records{Settings: area.settings},
		Connector: resumedesktop.Connector{Owner: owner},
		Folders:   resumedesktop.Folders{Authority: area.authority, Folders: area.folders, Desktop: area.facts, Slot: slot, Runtime: area.facts.Runtime},
		Desktop:   area.facts, Authority: resumedesktop.Reservation{Owner: reservation}, Slot: slot,
		Timers: systemclock.System{}, BuildID: r.buildID,
	})
	r.connection = connectionsvc.New(connectionsvc.Dependencies{
		Records: startdesktop.Records{Settings: area.settings}, Starts: connectiondesktop.Starts{Owner: owner},
		Resume: connectiondesktop.Resume{Owner: resume}, Keys: connectiondesktop.Keys{Custody: r.custody.Custody},
		Reservation: authoritydesktop.Reservation{Authority: area.authority}, Slot: area.slot,
		Taken: func() bool { return reservation.Held(context.Background()) }, Busy: area.slot.Busy,
		Earlier:  func() bool { host, _ := area.host(); return tunnelinfra.Held(host.Root) },
		Receipts: r.launch.receipts, Desktop: area.facts, Timers: systemclock.System{}, Now: time.Now, NewID: folderdesktop.NewID,
	})
	r.authority = area.calls(r.connectionCommanded)
	r.connecting = connectiondesktop.Calls{Connection: r.connection, State: r.document.Shown, Claim: r.document.Claim}
}

// connectionMoved ends the waits of the window: a file mark moved.
func (r *nativeRuntime) connectionMoved() {
	_, _ = r.connection.Moved(context.Background(), connectionsvc.MovedCommand{})
}

// connectionCommanded tells the connection's owner that a change of the
// authority begins, or that it was answered.
func (r *nativeRuntime) connectionCommanded(ctx context.Context, answered bool) {
	_, _ = r.connection.Commanded(context.WithoutCancel(ctx), connectionsvc.CommandedCommand{Answered: answered})
}

// closeConnection ends what Farol does by itself with the connection. It stops
// no connector: the tunnel ends with its own owner.
func closeConnection(s *connectionsvc.Service) error {
	_, err := s.Close(context.Background(), connectionsvc.CloseCommand{})
	return err
}

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection and with an owed approval, before anything a start or a
// publication would write to is frozen.
func (r *nativeRuntime) closeOwnWork() error {
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	err := desktop.Owned(r.connection, closeConnection)()
	if err != nil {
		return err
	}
	return desktop.Owned(r.document, (*policydesktop.Document).StopRestores)()
}

// settleStop releases the original Stop an earlier run left unfinished. The
// store it asks is opened by the start this is asked after.
func (r *nativeRuntime) settleStop(ctx context.Context, proven bool) (bool, error) {
	return r.store.SettleInheritedStop(ctx, proven)
}

// releaseStore ends the tunnel client of this run and only then lets go of the
// profile's store, which the next core takes before it settles what this one
// left unknown. Where the client's end is not confirmed the store stays held
// until this process ends, which also closes the pipe of the client's anchor.
func (r *nativeRuntime) releaseStore() error {
	err := desktop.Owned(r.tunnel, (*tunneldesktop.Adapter).Close)()
	if err != nil {
		return err
	}
	return desktop.Owned(r.store, (*accessrepo.Store).Close)()
}

// factsMethods is the route of the facts the desktop pushes.
func (r *connectionOwners) factsMethods() map[string]desktop.Method {
	return desktop.When(r.desktopFacts != nil, func() map[string]desktop.Method { return hostdesktop.Methods(r.desktopFacts) })
}
