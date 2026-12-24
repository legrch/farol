package container

import (
	"cmp"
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
	resumedesktop "github.com/legrch/farol/modules/computer/desktop/resume"
	startdesktop "github.com/legrch/farol/modules/computer/desktop/start"
	tunneldesktop "github.com/legrch/farol/modules/computer/desktop/tunnel"
	"github.com/legrch/farol/modules/computer/infra/admission"
	"github.com/legrch/farol/modules/computer/infra/peer/image"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	imagect "github.com/legrch/farol/modules/release/contracts/image"
	"github.com/legrch/farol/modules/task/app/capabilities/budget"
	clientport "github.com/legrch/farol/modules/task/app/ports/client"
	"github.com/legrch/farol/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/modules/task/app/services/handoff"
	"github.com/legrch/farol/modules/task/app/services/selection"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	handoffdesktop "github.com/legrch/farol/modules/task/desktop/handoff"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/modules/task/infra/clients/provider"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/intent"
	publicationpeer "github.com/legrch/farol/modules/task/infra/peer/publication"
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

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call.
func (a *taskArea) handoff() *handoffdesktop.Ingress {
	shared, current, chats := a.sharedLifetime(), a.owned.ingress, a.owned.conversations
	grants := publicationpeer.Grants{Publication: current.taskPublication(), HostID: a.read.HostID, Scratch: shared.Scratch(),
		Verifier: a.codexOf().native.Verifier, Now: a.codexOf().read.Now, See: a.read.Handoff.See, Control: a.read.Handoff.Control,
		Retained: new(publicationpeer.Retained)}
	deadlines := budget.New(time.Now, context.WithDeadline)
	turns := handoffdesktop.Turns{Fingerprint: intent.Fingerprint, Progress: progress.NewProgress, Budget: deadlines}
	over := func(p *TaskProfile) handoffsvc.Dependencies {
		return handoffsvc.Dependencies{
			Origin:  clientport.ProfileOrigin{ProfileID: chats.Peer().ProfileId, BackendGeneration: chats.Peer().BackendGeneration, OwnerID: chats.Owner()},
			Journal: delegation.Held(p, func(p *TaskProfile) repo.ProfileJournal { return p.journal }), Grants: grants,
			Revisions: codexclient.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}}
	}
	return handoffdesktop.New(handoffdesktop.Config{Rights: handoffdesktop.Rights(a.read.Handoff), Grants: grants, Budget: deadlines, Retire: shared.Retire,
		Tasks: func() (handoffdesktop.Tasks, error) {
			p, err := shared.Open()
			return handoffdesktop.Served(p.service(), err, turns, over(p))
		},
		Owner: func() (handoffdesktop.Owned, error) {
			p, err := shared.Open()
			return handoffdesktop.ServedOwner(p.service(), err, turns, over(p), publicationpeer.Owners{Grants: grants})
		}})
}

// closeCodexRead shuts the read before the handoff ends the lifetime they share,
// ends the handoff, which joins its calls, and then ends the read, which lets go
// of the scratch.
func (r *nativeRuntime) closeCodexRead() error {
	_, shut := r.codexRead.Shut(context.Background(), selection.ShutCommand{})
	retired := r.handoff.Retire(context.Background())
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return cmp.Or(shut, retired, err)
}

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection, before anything a start would write to is frozen.
func (r *nativeRuntime) closeOwnWork() error {
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	return desktop.Owned(r.connection, closeConnection)()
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
