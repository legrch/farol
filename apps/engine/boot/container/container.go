package container

import (
	"context"

	chathistory "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/history"
	chatarchive "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/continuity"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	chathandoff "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	chatsession "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/exchange"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/native/fresh"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/delivery"
	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/stop"
	computerport "github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	connectionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connectorsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/execution"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	hostservice "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingssvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	launchcommand "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/launch"
	publicationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/admission"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	rootinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/root"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	stageinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/stage"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	modelsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/model"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	routesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/route"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/task/infra/peers/publication"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/assembly"
	"github.com/legrch/farol/pkg/envelope"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	"github.com/legrch/farol/pkg/profile"
)

// nativeRuntime is the composed serve of one launch: the build that runs it, its
// lifetime and the record of what it owns.
type nativeRuntime struct {
	buildID  string
	lifetime desktoplifetime.Lifetime
	owners
}

// owners is what Close, the retirement freeze, Methods or a request reads. The
// start records an owner here as soon as it exists, so a later failure releases
// it.
type owners struct {
	browser                  *exchange.Exchange
	conversations            *ChatIngress
	results                  *result.Native
	profile                  *profile.Qualified
	store                    *accessrepo.Store
	journal                  *chatrepo.Repository
	chat                     *chatlifecycle.Service
	ingress                  *ComputerIngress
	connector                *Connector
	mutations                *writeOwner
	settingsDelivery         *delivery.Capability
	settings                 *settingssvc.Service
	settingsClaim            func(string) error // of the document's own set, which outlives the root's
	custody                  *custodyapp.Service
	folders                  *foldersvc.Service
	folderAdmissions         folderrpc.Admissions
	tunnel                   *tunnelsvc.Service
	mutationStore            *mutationrepo.Repository
	stageOwner               *stageinfra.Owner
	handoffRepo              *handoffrepo.Repository
	historyOrigin            *chathandoff.HistoryOrigin
	retirement               *chathandoff.Retirement
	fresh                    *fresh.Session
	session                  *chatsession.Service
	historicalProcessUnknown bool
	historyAuthority         *chathistory.Capability
	history                  *chathandoff.HistoryReader
	retiredArchive           *chatarchive.Service
	codexRead                *selection.Service
	handoff                  *handoffsvc.Run
	tabs                     *registry.Service
	operations               *chatoperation.Service
	support                  func() *evidencerpc.Server // the support report over the connector's log
	savedChat                *chatsaved.Service
	prepared                 *chattask.Service
	reads                    *chatread.Service
	contexts                 *continuity.Service
	launch                   launchOwners
	connectionOwners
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
	judge         computercapability.TunnelJudge
	modelRollback *modelsvc.Service
	codexRoute    *routesvc.Service
	// log is the operations log of this backend.
	log *auditsvc.Lifetime
}

// required checks the owners selected for this launch before it can serve.
// A tunnel is joined later by Connect. No startup requires a live connection.
func (r *owners) required(launch launchcommand.Launch[*tasklaunch.Read, *shellinfra.Config]) error {
	stateless := launch.StateDirectory == ""
	return assembly.Require(
		assembly.Part{Name: "a qualified profile", Present: r.profile != nil},
		assembly.Part{Name: "an access store", Present: r.store != nil},
		assembly.Part{Name: "a Chat journal", Present: r.journal != nil},
		assembly.Part{Name: "a browser exchange", Present: r.browser != nil},
		assembly.Part{Name: "a result store", Present: r.results != nil},
		assembly.Part{Name: "a Chat lifecycle", Present: r.chat != nil},
		assembly.Part{Name: "a conversation registry", Present: r.conversations != nil},
		assembly.Part{Name: "a Computer ingress", Present: r.ingress != nil},
		assembly.Part{Name: "a connector", Present: r.connector != nil},
		assembly.Part{Name: "a ChatGPT tab registry", Present: r.tabs != nil},
		assembly.Part{Name: "a fresh session", Present: r.fresh != nil, Optional: !launch.Fresh()},
		assembly.Part{Name: "a settings writer", Present: r.settings != nil, Optional: stateless},
		assembly.Part{Name: "a folder service", Present: r.folders != nil, Optional: stateless},
		assembly.Part{Name: "a connection service", Present: r.connection != nil, Optional: stateless},
		assembly.Part{Name: "a mutation owner", Present: r.mutations != nil, Optional: !launch.SettingsMutations},
		assembly.Part{Name: "an operations ledger", Present: r.operations != nil, Optional: stateless},
		assembly.Part{Name: "a conversation store", Present: r.savedChat != nil, Optional: stateless},
		assembly.Part{Name: "a prepared task owner", Present: r.prepared != nil, Optional: stateless},
		assembly.Part{Name: "a read-only task owner", Present: r.reads != nil, Optional: stateless},
		assembly.Part{Name: "a selected read", Present: r.codexRead != nil, Optional: launch.CodexRead == nil},
		assembly.Part{Name: "a task handoff", Present: r.handoff != nil, Optional: launch.CodexRead == nil},
	)
}

// ComputerIngress belongs to trusted root composition. It never restores live
// membership from history, an operation body or approval. Publication and actual
// Chat admission are separate one-shot effects. The first slice admits only fresh
// ordinary list/read intents; it performs no browser/provider dispatch.
//
// The root's four locks are constructed once, in compose. The publication
// service owns the fence, the uncertainty, the retirement, the publication
// record and the attached renewal they guard (see its lock order). The read
// intent service takes the same instances for the previews and consumed Task and
// Turn IDs; the connector's route holder takes the state lock.
type ComputerIngress struct {
	// held is this root as its owners share it.
	held rootinfra.Root
	root *publication.Service
	// published is the one contract a neighbor reads root through.
	published *publicationct.Contract
	// The interface keeps the root joins testable at the native storage
	// boundary. Public construction still takes the concrete qualified Store;
	// it cannot select a weaker authority owner.
	store accessrepo.Held
	// continuity is the same Store's record of folder changes.
	continuity          computerrepo.ContinuityCustody
	stopOwner           *stop.Capability
	intents             *intentsvc.Service // read intents over the root's gates
	native              computerstore.Files
	clock               computerport.Clock
	peer                wire.Context
	ownerID, computerID string
	operations          *claimcap.Capability // claim set of this lifetime over the state lock
	route               *execution.Holder
	typed               workspacerpc.Typed // the calls of the typed contract
	taskCurrentSource   publicationpeer.Resolver
	// The late parts: trusted composition assigns them after the connector is
	// built, and the connector reads them when it calls.
	mutations *writeOwner
	processes computercapability.ShellSelection
	codexRead *selection.HostRead
	handoff   *handoffsvc.Run
}

// What the services answer the session for the slot of a root.
type (
	connectorPublications struct {
		publication.Session[*ConnectorParts]
	}
	connectorOwners struct {
		connectorsvc.Session[*ConnectorParts]
	}
	connectorRoutes struct {
		execution.Session[*ConnectorParts]
	}
)

// Connector implements the ports of the one connector session of a backend
// lifetime over one root. The session service is the only writer of the slot.
type Connector struct {
	connectorPublications
	connectorOwners
	connectorRoutes
	// Service is the session of the one slot.
	Service *sessionsvc.Service[*ConnectorParts]
	// confirmations records that ChatGPT called over a slot's socket.
	confirmations settingssvc.Confirmations
	// Lifetime is the backend lifetime and Cancel ends it.
	Lifetime context.Context
	Cancel   context.CancelFunc
	Native   func() computerstore.Files
	Journal  computerrepo.ConnectorJournal
	Clock    computerport.Clock
	Dial     func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error)
	// AuditFilter is selected by trusted composition only; nil makes audit
	// text unavailable.
	AuditFilter processsvc.AuditScalarFilter
	// Observe selects the physical workspace observer of one original seal.
	Observe func(processsvc.Seal) (computerclient.ObservationWorkspace, error)
	// Log is the root's operations log: on the host pipe, and to the process
	// attached to a slot under that slot's path authority.
	Log auditrpc.Pipes

	// root is the publication state of the root and claims consumes one
	// ingress operation ID in its one claim set.
	root     *publication.Service
	claims   func(string) error
	identify func() computerclient.ConnectorIdentity
	// status is the Access Store's current approval generation.
	status func(context.Context) (uint64, bool, error)
	// edits and commands are the root's mutation owner as it is now, and shell
	// the selected shell producer, nil when none was composed.
	edits        func() mutationsvc.Writer
	commands     func() processsvc.Writer
	shell        func() computercapability.ShellSelection
	shellRefusal processdomain.NativeRefusalReason
	codex        func() *selection.HostRead
	handoff      func() *handoffsvc.Run
	typed        workspacerpc.Typed
	auditSlots   chan struct{}
	// home answers the ports of the slots. Composition makes it once: ports
	// compare it.
	home *sessionsvc.SlotHome[*ConnectorParts]
}

// ConnectorParts are the parts of one slot the session service never inspects:
// the host guard and concrete owner, the route with its socket methods and built
// renewal scope, and the renewal scope once the slot started. The ports write
// each field once, in that order.
type ConnectorParts struct {
	Guard *publication.Guard
	Owner *connectorsvc.Service
	Route *execution.Route
	// Scratch reads a self-test's fixture in the files Route serves; nil without
	// a workspace.
	Scratch computerstore.ScratchReader
	Methods map[string]envelope.Method
	publication.Renewals
}

// TaskProfile joins one backend's trusted values to Task's profile lifetime,
// which owns the journal owners, the original clients, the dispatch recheck and
// close. nativeRuntime must not expose it until trusted selection is connected.
type TaskProfile struct {
	lifetime *profilesvc.Service
	chat     *ChatIngress
	journal  *taskrepo.Profile
}

// ChatIngress is one Chat owner's live turns as composition reaches them: the one
// service of them, the published turns over it and the one sender of them. Peer,
// Owner and Facade are what they were built with.
type ChatIngress struct {
	*conversation.Turns
	peer    wire.Context
	owner   string
	Facade  *conversation.Facade
	Service *turn.Service
	Sender  *dispatch.Service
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
	*ledgercap.Capability[*mutationsvc.Attempt, *processsvc.Attempt, *selftestsvc.Attempt]
	SelfTest *selftestsvc.Service
}
