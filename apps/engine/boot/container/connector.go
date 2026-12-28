package container

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	hostservice "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	resumesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	auditdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/audit"
	authoritydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/authority"
	connectiondesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connection"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/connector"
	custodydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/custody"
	folderdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/folder"
	hostdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/host"
	policydesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/policy"
	resumedesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/resume"
	selftestdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/selftest"
	settingsdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/settings"
	startdesktop "github.com/legrch/farol/apps/engine/modules/computer/desktop/start"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	recoverypeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peer/continuity"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/peer/image"
	processinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	selftestinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/selftest"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/rpc/workspace"
	imagect "github.com/legrch/farol/apps/engine/modules/release/contracts/image"
	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/desktop/delegation"
	handoffdesktop "github.com/legrch/farol/apps/engine/modules/task/desktop/handoff"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	progress "github.com/legrch/farol/apps/engine/modules/task/infra/clients/provider"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/intent"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peer/publication"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/netgex/rpc"
)

// TypedCalls builds the registry of the typed contracts, which has no
// listener, and opens the listed procedures for the desktop. A procedure that is
// registered and not listed here is served nowhere. An interceptor given to the
// server runs once around each call.
func TypedCalls() (connectordesktop.Typed, error) {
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
		return connectordesktop.Typed{}, err
	}
	return connectordesktop.Typed{Read: workspacerpc.Read(opened), List: workspacerpc.List(opened), Search: workspacerpc.Search(opened),
		Catalogue: workspacerpc.Catalogue(opened), Bootstrap: workspacerpc.Bootstrap(opened),
		ReadAuthorization: workspacerpc.ReadAuthorization}, nil
}

// connector is the one connector of this root. The late parts are read from the
// root when called.
func (s *ComputerIngress) connector(ctx context.Context, buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*connectordesktop.Connector, error) {
	return ComputerConnector(ctx, s.held, s.root, s.typed, func() *settingsdesktop.Owner { return s.mutations }, func() computercapability.ShellSelection { return s.processes },
		func() *delegation.HostRead { return s.codexRead }, func() *handoffdesktop.Ingress { return s.handoff }, buildID, journal, clock, start, originalStop, restriction)
}

// ComputerConnector composes the one connector of a root. Its admission is
// constructed here, once per backend lifetime. mutations, shell, codex and handoff
// answer with what the root has when the connector is called.
func ComputerConnector(ctx context.Context, held rootinfra.Root, root *publication.Service, typed connectordesktop.Typed,
	mutations func() *settingsdesktop.Owner, shell func() computercapability.ShellSelection, codex func() *delegation.HostRead, handoff func() *handoffdesktop.Ingress,
	buildID string, journal computerrepo.ConnectorJournal, clock computerport.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error),
	originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (connector *connectordesktop.Connector, err error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	connector, err = connectordesktop.New(ctx, connectordesktop.Dependencies{
		Publications: root, Claims: held.Claim,
		Identify: connectordesktop.IdentityOf(func() string { return buildID }, held.Identity),
		Native:   held.Native,
		Status: func(ctx context.Context) (uint64, bool, error) {
			status, err := held.Store().Status(ctx)
			return status.Generation, status.ApprovalPresent, err
		},
		Authority: connectordesktop.Approval(settingsAuthority(held, root)),
		Writer:    func() connectordesktop.Writer { return connectordesktop.WriterOf(mutations().Writer(root)) },
		Shell:     shell,
		Reads: func(slot *connectordesktop.Slot) (map[string]envelope.Method, *connectordomain.CodexRead) {
			return codexMethods(connector.Lifetime, root, codex(), handoff(), slot)
		},
		Typed: typed, Journal: journal, Clock: clock, Dial: start, Admission: admission.New(), OriginalStop: originalStop, Restriction: restriction,
		AuditFilter: processinfra.NewScalarFilter(), Observe: connectordesktop.Observer(processinfra.NewObservationWorkspace), ValidRoot: profile.ValidPath,
	})
	return connector, err
}

// selfTest is the self-test of this root over the slots of connector.
func (s *ComputerIngress) selfTest(connector *connectordesktop.Connector) selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort] {
	return ConnectorSelfTest(s.held, s.root, connector, func() *settingsdesktop.Owner { return s.mutations }, func() computercapability.ShellSelection { return s.processes })
}

// ConnectorSelfTest is the self-test of a root over the slots of connector.
// Everything is read from the root when called.
func ConnectorSelfTest(held rootinfra.Root, root *publication.Service, connector *connectordesktop.Connector, mutations func() *settingsdesktop.Owner,
	shell func() computercapability.ShellSelection) selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort] {
	return selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort]{Sessions: connector.Service, Host: connector, Root: &selftestdesktop.Root[*connectordesktop.Slot]{
		Owner:    func() selftestdesktop.Owner { return selftestdesktop.Owner(mutations().Scratch()) },
		Joined:   func() bool { return mutations().Joined(root) },
		Identity: selftestdesktop.IdentityOf(held.Identity),
		Launch:   func() computercapability.ShellSelection { return connectordesktop.SelectShell(shell()) },
		Route:    selftestdesktop.Routes(connectordesktop.SlotRoute[*connectordesktop.Slot]),
		Bridge: selftestdesktop.Bridge{Failure: selftestinfra.Failure, FileRequest: selftestinfra.FileRequest, Outcome: selftestinfra.Outcome,
			Checks: func(w selftestdesktop.Workspace) selftestdesktop.Checker { return selftestinfra.Workspace(w) },
			Shell: func(config selftestdesktop.ShellConfig) selftestdesktop.Process {
				return selftestinfra.NewShell(selftestinfra.ShellConfig(config))
			}}}}
}

// SelfTestSelection selects the slot of one self-test request from the self-test
// that join gives then.
func SelfTestSelection(join func() selftestdesktop.Join[*connectordesktop.Slot, connectordesktop.SlotPort]) func(context.Context) (*selftestsvc.Slot, error) {
	return func(ctx context.Context) (*selftestsvc.Slot, error) { return join().Select(ctx) }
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
	reserving  authoritydesktop.Reservation
	starting   lateStarts
	client     tunnelsvc.Client
	connection *connectionsvc.Service
	// judge is connection as the tunnel's owner asks it, nil without one.
	judge      computercapability.TunnelJudge
	authority  authoritydesktop.Calls
	codexRoute *routesvc.Service
	// log is the operations log of this backend.
	log auditdesktop.Log
}

// newAdmissions is what the desktop alone knows and the connector's one slot.
// Until the facts were pushed, admission is closed. An app that runs from a
// private copy of the installed image has the copy rechecked over images before
// each start.
func newAdmissions(images *imagect.Contract) (*hostservice.Service, *admission.Slot) {
	return hostservice.New(hostservice.Dependencies{Image: image.New(images), Program: connectorMCP().Program}), new(admission.Slot)
}

// startConnection composes the change of the authority and the life of the
// connection over the composed area. It starts the timer that checks a running
// transport; nothing else runs until the desktop asks.
func (r *nativeRuntime) startConnection(area *authorityArea) {
	area.facts = hostdesktop.Desktop{Owner: r.desktopFacts, Notify: r.connectionMoved, Recovered: recoverypeer.New(r.contexts)}
	area.compose()
	r.reserving.Authority, r.client = area.authority, area.tunnel
	r.folders, r.folderAdmissions = area.folders, area.folderAdmissions()
	r.ingress.checkOwner.Holds(r.slot, systemclock.System{})
	r.ingress.checkOwner.Judges(connectorsvc.CheckReadiness{
		Records: startdesktop.Records{Settings: area.settings}, Process: custodydesktop.Process{Tunnel: area.tunnel.State, Starts: area.starts},
		Claims: r.claims, Recovered: area.facts, BuildID: r.buildID,
	})
	reservation, slot := startdesktop.Reservation{Authority: area.authority}, resumedesktop.Slot{Owner: area.slot}
	owner := area.starts.Service
	resume := resumesvc.New(resumesvc.Dependencies{
		Records: resumedesktop.Records{Settings: area.settings, Now: time.Now}, Checks: folderdesktop.Records{Settings: area.settings},
		Connector: resumedesktop.Connector{Owner: owner},
		Folders:   resumedesktop.Folders{Authority: area.authority, Folders: area.folders, Desktop: area.facts, Slot: slot, Runtime: area.facts.Runtime},
		Desktop:   area.facts, Authority: resumedesktop.Reservation{Owner: reservation}, Slot: slot,
		Timers: systemclock.System{}, BuildID: r.buildID,
	})
	area.resume = connectiondesktop.Resume{Owner: resume}
	r.connection = connectionsvc.New(connectionsvc.Dependencies{
		Records: startdesktop.Records{Settings: area.settings}, Starts: connectiondesktop.Starts{Owner: owner},
		Resume: area.resume, Keys: connectiondesktop.Keys{Custody: r.custody},
		Reservation: authoritydesktop.Reservation{Authority: area.authority}, Slot: area.slot,
		Taken: func() bool { return reservation.Held(context.Background()) }, Busy: area.slot.Busy,
		Earlier:  func() bool { host, _ := area.host(); return tunnelinfra.Held(host.Root) },
		Receipts: r.launch.receipts, Desktop: area.facts, Timers: systemclock.System{}, BuildID: r.buildID, Now: time.Now, NewID: folderdesktop.NewID,
		CommandsEnded: func(ctx context.Context, within time.Duration) bool { return r.connector.CommandsEnded(ctx, within) },
	})
	r.judge = tunnelJudge{r.connection}
	r.authority = area.calls(r.connectionCommanded)
	r.codexRoute = area.codexRoutes(r.connectionCommanded)
	// A settled read of the settings waits for a change under way too.
	r.document.Changing = func() bool { return reservation.Held(context.Background()) }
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
func (a *taskArea) handoff(measured *policydesktop.Measured) *handoffdesktop.Ingress {
	shared, current, chats := a.sharedLifetime(), a.owned.ingress, a.owned.conversations
	grants := publicationpeer.Grants{Publication: taskPublication(current.published), HostID: a.read.HostID, Scratch: shared.Scratch(),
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

// closeOwnWork ends the selected Codex read and then what Farol does by itself
// with the connection and with an owed approval, before anything a start or a
// publication would write to is frozen.
func (r *nativeRuntime) closeOwnWork() error {
	if err := r.closeCodexRead(); err != nil {
		return err
	}
	err := lifetime.Owned(r.connection, closeConnection)()
	if err != nil {
		return err
	}
	return lifetime.Owned(r.document, (*policydesktop.Document).StopRestores)()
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
