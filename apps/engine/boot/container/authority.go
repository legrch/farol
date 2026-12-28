package container

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	continuitysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/continuity"
	custodysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	deliverysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/delivery"
	editsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/edit"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	hostsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/operation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	resumesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/resume"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	startsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/start"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	servercommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	connectordesktop "github.com/legrch/farol/apps/engine/modules/computer/inbound/desktop/connector"
	routect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/route"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	documentpeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/policy"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	tunnelinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/tunnel"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/publication"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	sourceapp "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	routepeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/route"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
	settingsnative "github.com/legrch/farol/apps/engine/modules/task/infra/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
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
	facts     hostsvc.Desktop
	starts    *lateStarts
	authority *authoritysvc.Service
	// resume is told what a change ended, once it is composed.
	resume resumesvc.Connection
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
	lifecycle := lifecyclesvc.Launch{Owner: r.launch.lifetime}
	// Nothing but the session itself serves the connector in this process.
	session := &sessionsvc.Starts{Sessions: r.connector.Sessions(), Home: r.connector.Edits(), Publication: publication.Borrow(r.ingress.root).Acknowledged,
		LifecycleRoot: computerAuthority(a.directory), NewID: profile.NewID, Digests: connectorinfra.Digest{},
		Unavailable: workspacect.StoreUnavailable, WithTimeout: context.WithTimeout, Closes: new(sync.Mutex), State: new(sync.Mutex)}
	a.slot, a.starts = r.slot, &r.starting
	a.tunnel = tunnelsvc.Client{Service: func() *tunnelsvc.Service { return r.tunnel }, Host: a.host,
		// The folder is known before the desktop names what the client runs in.
		Unowned: func() error {
			host, _ := a.host()
			return tunnelinfra.Unowned(host.Root)
		}}
	a.authority = authoritysvc.New(authoritysvc.Dependencies{
		Records: settingssvc.Authorities{Settings: a.settings}, Stops: r.ingress.stopOwner,
		Continuity: continuitysvc.Transitions{Continuity: r.ingress.continuityOwner}, Lifecycle: lifecycle,
		Connector: startsvc.Connector{Tunnel: a.tunnel, Slot: a.slot, Session: session, Starts: a.starts,
			Ended: func(live bool) { a.resume.Ended(live) }},
		Receipts: r.launch.receipts, Desktop: a.facts, Changes: settingssvc.Changes{Settings: a.settings}, Folders: foldersvc.Approvals{Folders: a.folders},
		Slot: a.slot, Executing: func() bool { return !r.connector.Commands().CommandsEnded(context.Background(), 0) },
		Commanded: r.connectionCommanded, HandedOff: r.handedOff(), Now: time.Now, NewID: profile.NewID, AfterFunc: context.AfterFunc,
	})
	a.starts.Service = startsvc.New(startsvc.Dependencies{
		Records: settingssvc.Starts{Settings: a.settings}, Reservation: authoritysvc.Reservation{Authority: a.authority},
		Slot: a.slot, Stops: r.ingress.stopOwner, Lifecycle: lifecycle, Session: session, Tunnel: a.tunnel, Samples: a.tunnel,
		Keys: custodysvc.Keys{Custody: r.custody}, Receipts: r.launch.receipts, Desktop: a.facts,
		MCP: connectorMCP(),
		Log: auditsvc.NewConnectors(r.log, &sync.Mutex{}, profile.NewID, time.Now),
		Held: func() bool {
			host, known := a.host()
			return !known || tunnelinfra.Held(host.Root)
		},
		Shipped: a.facts.Shipped, BuildID: r.buildID, Now: time.Now, NewID: profile.NewID, Wait: systemclock.System{}.Wait,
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

// codexCheck checks a Codex, one that the desktop names or the chosen one, in
// folders of its own below the folder of the state directory that the desktop's own
// check used, so that what that one left is swept too.
func codexCheck(directory string) *probesvc.Service {
	return probesvc.New(probesvc.Dependencies{Probe: probe.New(filepath.Join(directory, "codex-host-probe"))})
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

// TaskCurrentSource derives what a publication carries for Task from the saved
// facts of its request.
func TaskCurrentSource() *sourcect.Contract {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	return sourcect.New(sourceapp.New(settingsnative.JSONDecoder{}, modelapp.Models{Policy: policy}))
}

// TaskCarrier derives what a publication of one profile carries for Task: the
// saved facts source answers for, joined with the approval published with them.
func TaskCarrier(profileID string, source publicationpeer.Resolver) documentpeer.Carrier {
	joined := publicationsvc.Profile{Publication: publicationsvc.New(publicationpeer.Sources{Owner: source}), ProfileID: profileID}
	return documentpeer.Carrier{Task: publicationpeer.Carrier{Join: joined}}
}

// SettingsDocuments serves the approval of the saved settings at a root, with
// what one publication carries for Task over source.
func SettingsDocuments(held rootinfra.Root, root *publication.Service, source publicationpeer.Resolver) *publication.Documents {
	return publication.NewDocuments(publication.DocumentDependencies{Root: root, Gate: new(sync.Mutex),
		Tasks: TaskCarrier(held.Identity().ProfileID, source), NewID: envelope.NewID, Now: time.Now})
}

// writeOwner composes a qualified exclusive journal/native owner of one root. Its
// bounded operation ledger also owns prepared external connector attempts;
// closing a connector must not discard their uncertainty or retirement fences.
// It never provisions/migrates storage or translates legacy Settings Task IDs.
// NativeRuntime owns this journal only in a qualified version 2 profile. The
// host route and legacy writer cutover have separate acceptance gates.
type writeOwner struct {
	mutationsvc.Root
	// The one ledger owns the records, their admission state and the one
	// ledger lock; the self-test service owns the self-test state that lock
	// guards and reaches it only through its own view.
	*operationsvc.Records[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]
	SelfTest *selftestsvc.Service
}

// SettingsMutations composes the Settings mutation owner of a root over a
// qualified exclusive journal/native owner.
func SettingsMutations(held rootinfra.Root, root *publication.Service, operations *operationsvc.Service, writes computercapability.MutationOwners) (*writeOwner, error) {
	if err := connectordesktop.Owned(root != nil); err != nil {
		return nil, err
	}
	return WriteOwner(mutationsvc.Root{ID: mutationsvc.RootOf(root), Identity: held.Identity, Renew: renewal(root),
		Authority: settingsAuthority(held, root), Clock: held.Clock, Fallback: accessrepo.Clock{}, Writes: writes}, held.Claim, operations)
}

// WriteOwner composes the mutation owner of an identified root over complete
// write owners. claim consumes one operation ID in claims, the root's one claim
// set.
func WriteOwner(root mutationsvc.Root, claim func(string) error, claims *operationsvc.Service) (*writeOwner, error) {
	root.Gate = func() mutationsvc.Gate { return &sync.Mutex{} }
	if err := root.Complete(envelope.ValidID); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	o := &writeOwner{Root: root}
	if err := o.compose(claim, claims); err != nil {
		return nil, workspacect.StoreUnavailable()
	}
	return o, nil
}

// compose builds the owner's one ledger and its self-test service: the
// self-test state first, which the ledger's rules read under its lock, then the
// ledger over its own lock and its root's claim set, then the service over its
// own view of that ledger.
func (o *writeOwner) compose(claim func(string) error, claims *operationsvc.Service) error {
	gate := func() selftestsvc.Gate { return &sync.Mutex{} }
	state, err := selftestsvc.NewState(gate)
	if err != nil {
		return err
	}
	o.Records, err = operationsvc.NewRecords[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt](operationsvc.LedgerDependencies{Gate: new(sync.Mutex), Claims: claims,
		Staging: operationsvc.Staging{Ready: o.Ready, Pending: state.Pending, Parent: state.Parent, Retire: state.Retire}}, claim)
	if err != nil {
		return err
	}
	view, err := o.Stages()
	if err != nil {
		return err
	}
	o.SelfTest, err = selftestsvc.New(selftestsvc.Dependencies{State: state, Ledger: view, Gate: gate, Collectors: func(original string) []string { return selftestsvc.Collectors(original, envelope.ValidID) }, Valid: envelope.ValidID, AfterFunc: context.AfterFunc, Timers: systemclock.System{}})
	return err
}

// own is this owner, and for a runtime without one an owner of nothing, whose
// every surface refuses.
func (o *writeOwner) own() *writeOwner { return cmp.Or(o, &writeOwner{}) }

// Edits is the owner of the edits over this owner's ledger, approval and engine.
// A nil owner has one that refuses.
func (o *writeOwner) Edits() *editsvc.Edits {
	o = o.own()
	return editsvc.New(editsvc.Dependencies{Ledger: o.Records, Renew: o.Renew, Valid: envelope.ValidID,
		Sizes:  func() computerclient.MutationDigester { return o.Writes.Digester },
		Engine: func() computercapability.SettingsEngine { return o.Settings() }})
}

// Scratch is the self-test's view of this owner as it is now. A nil owner has
// the zero value and one without its root has no engines: both refuse.
func (o *writeOwner) Scratch() selftestsvc.Scratch {
	o = o.own()
	id, engines := o.Engines()
	return selftestsvc.Scratch{Service: o.SelfTest, Repository: o.Writes.Repository, Native: o.Writes.Native, Engines: engines,
		Identity: selftestsvc.Owner{OwnerID: id.OwnerID, ProfileID: id.ProfileID, ComputerID: id.ComputerID}}
}

// Writer is this owner as a connector of root writes through it now: its
// ledger, whether it serves that root and its write owners. A nil owner has
// none of them.
func (o *writeOwner) Writer(root mutationsvc.RootID) connectordesktop.Writer {
	o = o.own()
	return connectordesktop.Writer{Edits: mutationsvc.WriterOf(o.Records, o.Serves(root), o.Writes), Commands: processsvc.WriterOf(o.Records, o.Writes.Repository)}
}

// Joined reports that this owner serves exactly root.
func (o *writeOwner) Joined(root mutationsvc.RootID) bool { return o.own().Serves(root) }

// Retire freezes this owner for retirement; a runtime without one has nothing
// to retire.
func (o *writeOwner) Retire() error {
	return lifetime.Owned(o, func(o *writeOwner) error {
		return o.Records.Retire(context.Background(), selftestsvc.Retirement{SelfTest: o.SelfTest})
	})()
}

// StopSelfTest, JoinSelfTest and JoinCollectors are this owner's steps of the
// runtime close: before the stage owner closes, after it, and after the
// connector has shut down.
func (o *writeOwner) StopSelfTest() error {
	_, err := o.SelfTest.StopAdmission(context.Background(), selftestsvc.StopAdmissionCommand{})
	return err
}

// JoinSelfTest joins the self-test's custody.
func (o *writeOwner) JoinSelfTest() error {
	_, err := o.SelfTest.JoinCustody(context.Background(), selftestsvc.JoinCustodyCommand{})
	return err
}

// JoinCollectors joins the self-test's collectors.
func (o *writeOwner) JoinCollectors() error {
	_, err := o.SelfTest.JoinCollectors(context.Background(), selftestsvc.JoinCollectorsCommand{})
	return err
}

// Delivery composes pending edit delivery over this sole mutation owner, which
// the runtime exposes instead of the raw edit methods. A nil owner and one
// without its root hold no clock, and are refused.
func (o *writeOwner) Delivery(store deliverysvc.Store) (*deliverysvc.Delivery, error) {
	o = o.own()
	id, clock := o.Held()
	return deliverysvc.NewDelivery(deliverysvc.DeliveryDependencies{
		Identity: deliverysvc.Identity{ProfileID: id.ProfileID, OwnerID: id.OwnerID, ComputerID: id.ComputerID},
		Gate:     new(sync.Mutex), ServiceGate: new(sync.Mutex),
		Store: store, Outcomes: o.Edits(), Clock: clock, NewID: envelope.NewID})
}
