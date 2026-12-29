package container

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	guidesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	hostservice "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	resumesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	startsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	recoverypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/continuity"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/peers/image"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	imagect "github.com/legrch/farol/apps/engine/modules/release/inbound/peers/image"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	tasksvc "github.com/legrch/farol/apps/engine/modules/task/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/rpc"
)

// TypedCalls builds the registry of the typed contracts, which has no
// listener, and opens the listed procedures for the desktop. A procedure that is
// registered and not listed here is served nowhere. An interceptor given to the
// server runs once around each call.
func TypedCalls() (workspacerpc.Typed, error) {
	server := connect.NewServer()
	workspacerpc.New().Register(server)
	opened, err := rpc.Bind(server, workspacerpc.OuterName,
		computerv1connect.WorkspaceServiceReadProcedure,
		computerv1connect.WorkspaceServiceListProcedure,
		computerv1connect.WorkspaceServiceSearchProcedure,
		computerv1connect.WorkspaceServiceCatalogueProcedure,
		computerv1connect.WorkspaceServiceBootstrapProcedure,
	)
	if err != nil {
		return workspacerpc.Typed{}, err
	}
	return workspacerpc.Typed{Read: workspacerpc.Read(opened), List: workspacerpc.List(opened), Search: workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened), Bootstrap: workspacerpc.Bootstrap(opened)}, nil
}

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
	reserving  authoritysvc.Reservation
	starting   lateStarts
	client     tunnelsvc.Client
	connection *connectionsvc.Service
	// judge is connection as the tunnel's owner asks it, nil without one.
	judge      computercapability.TunnelJudge
	codexRoute *routesvc.Service
	// log is the operations log of this backend.
	log *auditsvc.Lifetime
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed. An app that runs from a
// private copy of the installed image has the copy rechecked over images before
// each start.
func newAdmissions(images *imagect.Contract) (*hostservice.Service, *admission.Slot) {
	return hostservice.New(hostservice.Dependencies{Image: image.New(images), Program: connectorMCP().Program}), new(admission.Slot)
}

// checkOwner keeps the one settlement lifetime shared by Chat, RPC and Close.
func (a *authorityArea) checkOwner() (*checksvc.Owner, error) {
	return a.checks.Get(func() (*checksvc.Owner, error) {
		r := a.runtime
		return checksvc.New(checksvc.Dependencies{
			Store: r.store, Native: sessionsvc.Checks{Sessions: r.connector.Service}, Digester: connectorinfra.Digest{},
			Scope: checksvc.Scope{ProfileID: r.ingress.peer.ProfileId, OwnerID: r.ingress.ownerID, ComputerID: r.ingress.computerID},
			Slot:  r.slot, Timers: systemclock.System{},
			Readiness: checksvc.Readiness{
				Records: settingssvc.Starts{Settings: a.settings}, Process: startsvc.Process{Tunnel: a.tunnel.State, Starts: a.starts},
				Claims: r.claims, Recovered: a.facts, Attachments: custodysvc.Checks{Custody: r.custody}, BuildID: r.buildID,
			},
		})
	})
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *nativeRuntime) startConnection(area *authorityArea) error {
	area.facts = hostservice.Desktop{Owner: r.desktopFacts, Notify: r.connectionMoved, Recovered: recoverypeer.New(r.contexts)}
	area.compose()
	r.reserving.Authority, r.client = area.authority, area.tunnel
	r.folders, r.folderAdmissions = area.folders, area.folderAdmissions()
	checks, err := area.checkOwner()
	if err != nil {
		return err
	}
	r.ingress.checkOwner = checks
	reservation := authoritysvc.Reservation{Authority: area.authority}
	owner := area.starts.Service
	resume := resumesvc.New(resumesvc.Dependencies{
		Records: settingssvc.Resumes{Settings: area.settings, Now: time.Now}, Checks: settingssvc.Folders{Settings: area.settings},
		Connector: startsvc.Resumes{Owner: owner},
		Folders:   authoritysvc.Resumes{Authority: area.authority, Slot: area.slot, Runtime: area.facts.Runtime},
		Desktop:   area.facts, Authority: reservation, Slot: area.slot,
		Timers: systemclock.System{}, BuildID: r.buildID,
	})
	area.resume = resumesvc.Connection{Owner: resume}
	r.connection = connectionsvc.New(connectionsvc.Dependencies{
		Records: settingssvc.Starts{Settings: area.settings}, Starts: startsvc.Connection{Owner: owner},
		Resume: area.resume, Keys: custodysvc.Connection{Custody: r.custody},
		Reservation: reservation, Slot: area.slot, Folders: foldersvc.Launches{Folders: area.folders, Facts: area.admissions},
		Taken: func() bool { return reservation.Held(context.Background()) }, Busy: area.slot.Busy,
		Earlier:  func() bool { host, _ := area.host(); return tunnelinfra.Held(host.Root) },
		Receipts: r.launch.receipts, Desktop: area.facts, Timers: systemclock.System{}, BuildID: r.buildID, Now: time.Now, NewID: profile.NewID,
		CommandsEnded: func(ctx context.Context, within time.Duration) bool {
			return r.connector.Commands().CommandsEnded(ctx, within)
		},
	})
	r.folderAdmissions.Guide = guidesvc.New(guidesvc.Dependencies{
		Settings: settingssvc.NewGuide(area.settings), Authority: authoritysvc.NewGuide(area.authority, func(line string) { _, _ = fmt.Fprintln(os.Stderr, line) }),
		Folder: foldersvc.NewGuide(area.folders), Connection: connectionsvc.NewGuide(r.connection),
		Resume: resumesvc.NewGuide(resume), BuildID: r.buildID, NewID: profile.NewID,
	})
	r.judge = tunnelJudge{r.connection}
	r.codexRoute = area.codexRoutes(r.connectionCommanded)
	return nil
}

// tunnelJudge is the connection's owner as the tunnel's asks it.
type tunnelJudge struct{ connection *connectionsvc.Service }

func (j tunnelJudge) Client(ctx context.Context, probed bool) (*computercapability.TunnelAdmission, error) {
	answer, err := j.connection.Client(ctx, connectionsvc.ClientQuery{Probed: probed})
	return (*computercapability.TunnelAdmission)(answer), err
}

func (j tunnelJudge) Admit(ctx context.Context, runtime string) (*computercapability.TunnelAdmission, error) {
	answer, err := j.connection.Admit(ctx, connectionsvc.AdmitQuery{Runtime: runtime})
	return (*computercapability.TunnelAdmission)(answer), err
}

func (j tunnelJudge) Judge(ctx context.Context, sample connectordomain.HealthSample) (*computercapability.TunnelJudgement, error) {
	answer, err := j.connection.Judge(ctx, connectionsvc.JudgeCommand{Sample: sample})
	return (*computercapability.TunnelJudgement)(answer), err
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

func sealGuide(s *guidesvc.Service) error {
	_, err := s.Close(context.Background(), guidesvc.CloseCommand{SealOnly: true})
	return err
}

func closeGuide(s *guidesvc.Service) error {
	_, err := s.Close(context.Background(), guidesvc.CloseCommand{})
	return err
}

// closeConnection ends what Farol does by itself with the connection. It stops
// no connector: the tunnel ends with its own owner.
func closeConnection(s *connectionsvc.Service) error {
	_, err := s.Close(context.Background(), connectionsvc.CloseCommand{})
	return err
}

// closeTunnel ends the tunnel client and joins its calls.
func closeTunnel(s *tunnelsvc.Service) error {
	_, err := s.Close(context.Background(), tunnelsvc.CloseCommand{})
	return err
}

// handoff composes the task methods of the connector where the launch turned
// them on, and the owner's own methods of the host pipe with or without that.
// Nothing opens until the first call. measured is what the desktop proved last of
// its Codex, which the owner's stop asks in every launch.
func (a *taskArea) handoff(measured func() *sourcect.Controls) *handoffsvc.Run {
	shared, current, chats := a.sharedLifetime(), a.owned.ingress, a.owned.conversations
	grants := publicationpeer.Grants{Publication: taskPublication(current.published), HostID: a.read.HostID, Scratch: shared.Scratch(),
		Verifier: a.codexOf().native.Verifier, Now: a.codexOf().read.Now, See: a.read.Handoff.See, Control: a.read.Handoff.Control,
		Retained: new(publicationpeer.Retained)}
	deadlines := budget.New(time.Now, context.WithDeadline)
	turns := tasksvc.Turns{Fingerprint: intent.Fingerprint, Progress: progress.NewProgress, Budget: deadlines}
	return handoffsvc.NewRun(handoffsvc.RunDependencies{Rights: handoffsvc.Rights(a.read.Handoff), Grants: grants, Budget: deadlines, Retire: shared.Retire,
		Clock: systemclock.System{}, WithDeadline: context.WithDeadline,
		Ways: publicationpeer.Owners{Grants: grants, Measured: publicationpeer.Measured(measured)},
		Open: func() (none handoffsvc.Dependencies, err error) {
			p, err := shared.Open()
			if err != nil {
				return none, err
			}
			served, err := profilesvc.NewHandoff(p.service(), turns.Build)
			return handoffsvc.Dependencies{
				Origin:  codex.ProfileOrigin{ProfileID: chats.Peer().ProfileId, BackendGeneration: chats.Peer().BackendGeneration, OwnerID: chats.Owner()},
				Journal: profilesvc.Held(p, func(p *TaskProfile) repo.ProfileJournal { return p.journal }), Lifetime: served, Grants: grants,
				Revisions: codexclient.Revisions{}, IDs: id.Random{}, Clock: systemclock.System{}}, err
		}})
}

// closeCodexRead shuts the read before the handoff ends the lifetime they share,
// ends the handoff, which joins its calls, and then ends the read, which lets go
// of the scratch. Each is asked whatever the one before it said, and what every
// one of them left is told.
func (r *nativeRuntime) closeCodexRead() error {
	_, shut := r.codexRead.Shut(context.Background(), selection.ShutCommand{})
	retired := r.handoff.Retire(context.Background())
	_, err := r.codexRead.Close(context.Background(), selection.CloseCommand{})
	return errors.Join(shut, retired, err)
}

// withdrawAndCloseRead ends the access of a closing run before it waits for the
// selected Codex read. The changes of the handoff end first, for what they came
// to is recorded under the publication.
func (r *nativeRuntime) withdrawAndCloseRead() error {
	r.handoff.Settle(context.Background())
	withdrawn := lifetime.Owned(r.ingress, func(s *ComputerIngress) error {
		_, err := s.root.Withdraw(context.Background(), publication.WithdrawCommand{})
		return err
	})()
	return errors.Join(withdrawn, r.closeCodexRead())
}

// closeChecks ends the settlement of a connection check, which may still write the
// attachment that its receipt proved to the settings.
func closeChecks(s *ComputerIngress) error { return s.checkOwner.Close(context.Background()) }

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection and with the settings, before anything a start or a
// publication would write to is frozen.
func (r *nativeRuntime) closeOwnWork() error {
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	err := errors.Join(
		lifetime.Owned(r.folderAdmissions.Guide, sealGuide)(),
		lifetime.Owned(r.connection, closeConnection)(),
		lifetime.Owned(r.folderAdmissions.Guide, closeGuide)(),
	)
	if err != nil {
		return err
	}
	err = lifetime.Owned(r.ingress, closeChecks)()
	if err != nil {
		return err
	}
	return lifetime.Owned(r.settings, stopOwnWork)()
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
	err := lifetime.Owned(r.tunnel, closeTunnel)()
	if err != nil {
		return err
	}
	return lifetime.Owned(r.store, (*accessrepo.Store).Close)()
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
func (r *nativeRuntime) begin(ctx context.Context, earlier lifecyclesvc.BeginCommand, start func(context.Context) error) error {
	computer, _, err := r.profile.Roots()
	if err != nil {
		return err
	}
	ctx = descriptor.AwaitPredecessor(ctx, time.Now().Add(predecessorPatience))
	err = accessrepo.Await(ctx, computer.Path)
	if err != nil {
		return descriptor.HeldBy(err, another)
	}
	earlier.Start = start
	_, err = r.launch.lifetime.Begin(ctx, earlier)
	return descriptor.HeldBy(err, another)
}

// handOver gives up what a successor asks for, in the order it asks. It waits at
// the store first, so all that was given up before the store is free when it
// gets there. Then it claims Chat's root, then the settings mutations.
func (r *nativeRuntime) handOver() error {
	return errors.Join(
		r.releaseStore(),
		lifetime.Owned(r.handoffRepo, (*handoffrepo.Repository).Close)(),
		lifetime.Owned(r.fresh, (*fresh.Session).Close)(),
		lifetime.Owned(r.mutationStore, (*mutationrepo.Repository).Close)(),
	)
}
