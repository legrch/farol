package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/session"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type connectorEndpoint = port.ConnectorTransport
type connectorStart func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (connectorEndpoint, error)

// Open attempts are bounded per recent window; the session service owns it.
const (
	connectorOpenBurst  = session.OpenBurst
	connectorOpenWindow = session.OpenWindow
)

// One slot belongs to this backend lifetime; the session service is the only
// writer of its state. Boot keeps the parts the service never inspects.
type computerConnector struct {
	session   *session.Service[*connectorParts]
	root      *ComputerIngress
	journal   port.ConnectorJournal
	lifetime  context.Context
	cancel    context.CancelFunc
	clock     port.Clock
	start     connectorStart
	mutations *SettingsMutationIngress
	processes connectorShellSelection
	// Selected by trusted composition only; nil makes audit text unavailable.
	auditFilter processsvc.AuditScalarFilter
	auditSlots  chan struct{}
	codexRead   *connectorCodexRead
	selfTests   selfTestRegistry
}

// connectorParts are the boot parts of one slot the session service never
// inspects: the concrete host guard and owner, the route with its socket
// methods and built renewal scope, and the renewal scope once the slot
// started. Open's ports write each field once, in that order. They move with
// the adapters (P6).
type connectorParts struct {
	guard   *connectorHostGuard
	owner   *connectorsvc.Service
	route   *ComputerRoute
	methods map[string]desktop.Method
	built   *connectorRenewalScope
	renewal *connectorRenewalScope
}
type connectorSlot = session.Slot[*connectorParts]
type connectorScope = session.Scope[*connectorParts]
type connectorHostGuard struct {
	mu          sync.Mutex
	root        *ComputerIngress
	lifetime    context.Context
	host        port.ConnectorHost
	publication connectordomain.Publication
	fence       uint64
	closed      bool
}

func (g *connectorHostGuard) WithConnectorCurrent(ctx context.Context, host port.ConnectorHost, inspect func(bool) error) error {
	if ctx == nil || inspect == nil {
		return computerUnavailable()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.root.guard.mu.Lock()
	defer g.root.guard.mu.Unlock()
	g.root.mu.Lock()
	defer g.root.mu.Unlock()
	current := !g.closed && ctx.Err() == nil && g.lifetime.Err() == nil && host == g.host &&
		!g.root.unknown && !g.root.guard.exhausted && g.root.guard.revision == g.fence &&
		g.root.publication != nil && connectordesktop.PublicationFromWire(g.root.publication.receipt) == g.publication
	return inspect(current)
}
func (g *connectorHostGuard) Close() { g.mu.Lock(); g.closed = true; g.mu.Unlock() }

// The one connector admission is constructed here, once per backend lifetime.
// A nil originalStop or restriction refuses the Close that needs it.
func newComputerConnector(ctx context.Context, root *ComputerIngress, journal port.ConnectorJournal, clock port.Clock, start connectorStart, originalStop port.OriginalStopValidator, restriction port.StopRestriction) (*computerConnector, error) {
	if ctx == nil || ctx.Err() != nil || root == nil || journal == nil || clock == nil || start == nil {
		return nil, computerUnavailable()
	}
	lifetime, cancel := context.WithCancel(ctx)
	s := &computerConnector{root: root, journal: journal, lifetime: lifetime, cancel: cancel, clock: clock, start: start, auditSlots: make(chan struct{}, 2), auditFilter: processinfra.NewScalarFilter()}
	var err error
	s.session, err = session.New(session.Dependencies[*connectorParts]{Lifetime: lifetime, Cancel: cancel, Admission: admission.New(), Clock: clock,
		Timers: systemclock.System{}, Root: s, OriginalStop: originalStop, Restriction: restriction, Unavailable: computerUnavailable,
		Settings: s, Gate: s, Recovery: s, Home: s, IDs: s, Codec: s, Parts: s, Journal: s, Observer: s, Checks: s, Verifier: s})
	if err != nil {
		cancel()
		return nil, computerUnavailable()
	}
	return s, nil
}

// enter takes the connector admission for code that has not moved into the
// session service yet.
func (s *computerConnector) enter(ctx context.Context) (*connectorScope, error) {
	return session.Enter(ctx, s.session)
}

// Root ports the session service calls; their root state moves in P10.
func (s *computerConnector) Claim(operation string) error { return s.root.claim(operation) }
func (s *computerConnector) DetachRenewal(parts *connectorParts) {
	s.root.mu.Lock()
	if parts != nil && s.root.renewal == parts.renewal {
		s.root.renewal = nil
	}
	s.root.mu.Unlock()
}
func (s *computerConnector) Resumable() bool {
	_, resumable := s.journal.(port.ConnectorResumer)
	return resumable
}
func (s *computerConnector) WithdrawConnector(ctx context.Context, participantID string) error {
	return s.journal.WithdrawConnector(ctx, participantID)
}
func (s *computerConnector) RecoveryDisposition(ctx context.Context, closed connectorRecoveryOrigin) string {
	return s.recoveryDisposition(ctx, closed.Recovery(), false)
}

// Open is reachable only on the inherited host pipe. Its caller supplies exact
// acknowledged settings provenance, never workspaces/capabilities or execution
// IDs. The wire request is validated before the session's admission, as for
// Close; the session service owns the Open sequence.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if desktop.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, computerUnavailable()
	}
	cmd := session.OpenCommand{OperationID: operation, Publication: connectordesktop.PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, Challenge: in.ChallengeSha256, LifecycleRoot: in.LifecycleRoot}
	if in.RecoveryFrom != nil {
		from := connectordesktop.BindingFromWire(*in.RecoveryFrom)
		cmd.RecoveryFrom = &from
	}
	out, err := s.session.Open(ctx, cmd)
	if err != nil {
		return nil, err
	}
	result := connectordesktop.OpenedToWire(out.Opened)
	return &result, nil
}

// Open ports the session service calls. Each reads boot state when called,
// never at construction; that state moves with the adapters (P6) and the root
// service (P10).
func (s *computerConnector) SettingsCurrent(ctx context.Context, publication connectordomain.Publication) error {
	_, err := s.root.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
	return err
}
func (s *computerConnector) RefreshApproval(ctx context.Context) error {
	return s.root.refreshCurrentApproval(ctx)
}
func (s *computerConnector) CurrentApproval(ctx context.Context, publication connectordomain.Publication) (authority.Approval, error) {
	var approval authority.Approval
	current, err := s.root.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
	if err != nil {
		return approval, err
	}
	err = current.WithCurrent(ctx, func(value *authority.Approval) error {
		if value == nil {
			return computerUnavailable()
		}
		approval = value.Clone()
		return nil
	})
	return approval, err
}

// HoldPublication serializes publication IO with the existing root's host
// admission paths.
func (s *computerConnector) HoldPublication(fn func() error) error {
	s.root.effects.Lock()
	defer s.root.effects.Unlock()
	return fn()
}
func (s *computerConnector) Identity() port.ConnectorIdentity {
	return port.ConnectorIdentity{BuildID: BuildID, ProfileID: s.root.peer.ProfileId, BackendGeneration: s.root.peer.BackendGeneration,
		OwnerID: s.root.ownerID, ComputerID: s.root.computerID}
}

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (s *computerConnector) Composition() port.ConnectorComposition {
	return port.ConnectorComposition{Write: s.mutations != nil, Shell: s.processes != nil && s.mutations != nil,
		Foreign: s.mutations != nil && s.mutations.computer != s.root}
}
func (s *computerConnector) NewID() (string, error)              { return desktop.NewID() }
func (s *computerConnector) ValidLifecycleRoot(path string) bool { return validProfilePath(path) }
func (s *computerConnector) ValidEndpoint(endpoint connectordomain.Endpoint) bool {
	return desktop.ValidateValue("ComputerConnectorEndpoint", connectordesktop.EndpointToWire(endpoint)) == nil
}
func (s *computerConnector) ValidOpened(opened connectordomain.Opened) bool {
	return desktop.ValidateValue("ComputerConnectorOpened", connectordesktop.OpenedToWire(opened)) == nil
}

// EncodeLaunch is the original launch file: one JSON line of the opened
// report under its lifecycle root and challenge.
func (s *computerConnector) EncodeLaunch(opened connectordomain.Opened, lifecycleRoot, challenge string) ([]byte, error) {
	data, err := json.Marshal(struct {
		Schema          string                       `json:"schema"`
		Opened          wire.ComputerConnectorOpened `json:"opened"`
		LifecycleRoot   string                       `json:"lifecycleRoot"`
		ChallengeSHA256 string                       `json:"challengeSha256"`
	}{"farol-go-connector/1", connectordesktop.OpenedToWire(opened), lifecycleRoot, challenge})
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
func (s *computerConnector) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return s.journal.WithSnapshot(ctx, participantID, inspect)
}

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (s *computerConnector) Guard(host port.ConnectorHost, publication connectordomain.Publication, fence uint64) (*connectorParts, port.ConnectorRevocation) {
	guard := &connectorHostGuard{root: s.root, lifetime: s.lifetime, host: host, publication: publication, fence: fence}
	return &connectorParts{guard: guard}, guard
}
func (s *computerConnector) Owner(parts *connectorParts, launch port.ConnectorLaunch) (port.ConnectorParticipant, error) {
	owner, err := connectorsvc.New(&sync.Mutex{}, s.journal, parts.guard, s.clock, launch)
	if err != nil {
		return nil, err
	}
	parts.owner = owner
	return owner, nil
}

// Route builds the slot's execution route and socket methods. The handlers
// are bound to the slot until the adapters are rekeyed to its parts (P6).
func (s *computerConnector) Route(parts *connectorParts, slot *connectorSlot, ceiling port.ConnectorExecutionCeiling) (*connectordomain.CodexRead, error) {
	route, err := computerRoute(s.journal, parts.owner, execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, s.root.native, s.clock)
	if err != nil {
		return nil, err
	}
	parts.route = route
	methods := route.Methods(s.root.peer)
	renewal := &connectorRenewalScope{guard: parts.guard, owner: parts.owner, seal: ceiling}
	route.beforeAdmission = func(ctx context.Context) error { return s.root.refreshApproval(ctx, renewal) }
	methods["computer.connector.verify"] = s.verificationMethod(slot)
	methods["computer.connector.catalogueverify"] = s.catalogueVerificationMethod(slot)
	methods["computer.connector.verification"] = s.verificationObservationMethodFor(slot)
	readSeal := s.codexReadSeal(slot)
	if readSeal != nil {
		methods[selectedCodexReadMethod] = s.selectedCodexReadRoute(slot, readSeal)
	}
	if s.mutations != nil {
		maps.Copy(methods, s.mutationMethods(slot))
		if s.processes != nil {
			maps.Copy(methods, s.processMethods(slot, s.processes))
		}
	}
	parts.methods, parts.built = methods, renewal
	if readSeal == nil {
		return nil, nil
	}
	value := connectordesktop.CodexReadFromWire(readSeal.selection)
	return &value, nil
}
func (s *computerConnector) Start(lifetime context.Context, parts *connectorParts, binding connectordomain.Binding) (port.ConnectorTransport, error) {
	return s.start(lifetime, connectordesktop.BindingToWire(binding), parts.methods)
}

// AttachRenewal makes the started slot's renewal the root's current one.
func (s *computerConnector) AttachRenewal(parts *connectorParts) {
	s.root.mu.Lock()
	s.root.renewal = parts.built
	parts.renewal = parts.built
	s.root.mu.Unlock()
}

// Renew is one proactive renewal attempt, bounded to five seconds.
func (s *computerConnector) Renew(ctx context.Context, parts *connectorParts) error {
	bounded, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	return s.root.refreshApproval(bounded, parts.renewal)
}

// Close validates the wire request and hands the slot's Close to the session
// service. The acknowledgement digest is taken over the exact reply bytes.
func (s *computerConnector) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if desktop.ValidateValue("ComputerConnectorClose", in) != nil {
		return nil, computerUnavailable()
	}
	parent := ""
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
	}
	var result *wire.ComputerConnectorClosed
	_, err := s.session.Close(ctx, session.CloseCommand{OperationID: operation, Binding: connectordesktop.BindingFromWire(in.Binding),
		OriginalStopParent: parent, Ordinary: in.Reason == nil, OwnerStop: in.Reason != nil && *in.Reason == "owner_stop",
		OwnerID: s.root.ownerID, ComputerID: s.root.computerID, Ledger: s.mutations,
		Acknowledge: func(recovery string) (string, error) {
			result = &wire.ComputerConnectorClosed{Binding: in.Binding, Closed: true, Recovery: &recovery}
			bytes, err := json.Marshal(result)
			if err != nil {
				return "", err
			}
			d := sha256.Sum256(bytes)
			return hex.EncodeToString(d[:]), nil
		}})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s *computerConnector) CurrentStopBinding(ctx context.Context) (connectorsvc.StopConnectorBinding, error) {
	out, err := s.session.CurrentStopBinding(ctx, session.CurrentStopBindingQuery{})
	if err != nil {
		return connectorsvc.StopConnectorBinding{}, err
	}
	b := out.Binding
	return connectorsvc.StopConnectorBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}, nil
}

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *computerConnector) VerifyOriginalClose(ctx context.Context, parentID, operationID, receiptDigest, backendGeneration, runtimeID string) error {
	_, err := s.session.VerifyOriginalClose(ctx, session.VerifyOriginalCloseQuery{ParentID: parentID, OperationID: operationID,
		ReceiptDigest: receiptDigest, BackendGeneration: backendGeneration, RuntimeID: runtimeID})
	return err
}

func (s *computerConnector) Shutdown() error {
	if s == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.shutdown(ctx)
}
func (s *computerConnector) shutdown(ctx context.Context) error {
	_, err := s.session.Shutdown(ctx, session.ShutdownCommand{})
	return err
}
func (s *computerConnector) Methods() map[string]desktop.Method {
	if s == nil {
		return nil
	}
	methods := map[string]desktop.Method{
		"computer.process.audit":          s.processAuditMethod(),
		"computer.connector.health":       s.healthMethod(),
		"computer.connector.polling":      s.pollingMethod(),
		"computer.connector.verification": s.verificationObservationMethod(),
		"computer.connector.open": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerConnectorOpen", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.ComputerConnectorOpen
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := s.Open(ctx, r.OperationID, body)
			var beforePublication *session.BeforePublication
			if errors.As(err, &beforePublication) {
				return &desktop.Outcome{Status: "refused", Code: "connector_open_refused_before_publication"}, nil
			}
			return desktop.Result(value, err)
		}},
		"computer.connector.close": {Handle: func(ctx context.Context, r desktop.Request) (*desktop.Outcome, error) {
			if r.OperationID == "" || ipc.ValidateJSON(r.Body) != nil || wire.Validate("ComputerConnectorClose", r.Body) != nil {
				return desktop.InvalidRequest()
			}
			var body wire.ComputerConnectorClose
			if json.Unmarshal(r.Body, &body) != nil {
				return desktop.InvalidRequest()
			}
			value, err := s.Close(ctx, r.OperationID, body)
			return desktop.Result(value, err)
		}},
	}
	for name, method := range s.selfTestMethods() {
		methods[name] = method
	}
	return methods
}
