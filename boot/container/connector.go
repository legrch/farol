package container

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/modules/chat/infra/repos/handoff"
	connectionsvc "github.com/legrch/farol/modules/computer/app/services/connection"
	hostservice "github.com/legrch/farol/modules/computer/app/services/host"
	resumesvc "github.com/legrch/farol/modules/computer/app/services/resume"
	auditdesktop "github.com/legrch/farol/modules/computer/desktop/audit"
	authoritydesktop "github.com/legrch/farol/modules/computer/desktop/authority"
	connectiondesktop "github.com/legrch/farol/modules/computer/desktop/connection"
	folderdesktop "github.com/legrch/farol/modules/computer/desktop/folder"
	hostdesktop "github.com/legrch/farol/modules/computer/desktop/host"
	memberdesktop "github.com/legrch/farol/modules/computer/desktop/lifecycle"
	policydesktop "github.com/legrch/farol/modules/computer/desktop/policy"
	resumedesktop "github.com/legrch/farol/modules/computer/desktop/resume"
	startdesktop "github.com/legrch/farol/modules/computer/desktop/start"
	tunneldesktop "github.com/legrch/farol/modules/computer/desktop/tunnel"
	"github.com/legrch/farol/modules/computer/infra/admission"
	"github.com/legrch/farol/modules/computer/infra/peer/image"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	tunnelinfra "github.com/legrch/farol/modules/computer/infra/tunnel"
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
	"github.com/legrch/farol/pkg/descriptor"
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
	// key changes. client is the tunnel those starts run, which it asks for one
	// that was left.
	reserving  authoritydesktop.Reservation
	starting   lateStarts
	client     tunneldesktop.Client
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
	r.reserving.Authority, r.client, r.folders = area.authority, area.tunnel, area.route()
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
	// A settled read of the settings waits for a change under way too.
	r.document.Changing = func() bool { return reservation.Held(context.Background()) }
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
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured *policydesktop.Measured) *handoffdesktop.Ingress {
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
			return handoffdesktop.ServedOwner(p.service(), err, turns, over(p), publicationpeer.Owners{Grants: grants, Measured: publicationpeer.Measured(measured.Held)})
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

// An update and a relaunch start an engine while the one before still ends.

// predecessorPatience is how long a start waits for the engine before it, for
// all its locks together. The launch root's owner waits as long for members, the
// first thing a fresh start asks, so the two do not add up. The desktop gives a
// start fifteen seconds.
const predecessorPatience = 5 * time.Second

// another is what a start says of a predecessor that stays.
const another = "another Farol is running with this profile"

// begin runs a start once its predecessor has let go of the store. A fresh
// start holds the launch root alone while it runs, and the predecessor needs
// that root to confirm its halt: waiting for the store while holding it would
// have each wait for the other.
func (r *nativeRuntime) begin(ctx context.Context, earlier memberdesktop.Earlier, start func(context.Context) error) error {
	computer, _, err := r.profile.Roots()
	if err != nil {
		return err
	}
	ctx = descriptor.AwaitPredecessor(ctx, time.Now().Add(predecessorPatience))
	err = accessrepo.Await(ctx, computer.Path)
	if err != nil {
		return descriptor.HeldBy(err, another)
	}
	return descriptor.HeldBy(r.launch.pipe.Begin(ctx, earlier, start), another)
}

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (r *nativeRuntime) handOver() error {
	return errors.Join(
		r.releaseStore(),
		desktop.Owned(r.handoffRepo, (*handoffrepo.Repository).Close)(),
		desktop.Owned(r.fresh, (*fresh.Session).Close)(),
		desktop.Owned(r.mutationStore, (*mutationrepo.Repository).Close)(),
	)
}
