package boot

import (
	"context"
	"maps"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	"github.com/legrch/farol/modules/computer/app/services/session"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/infra/admission"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

type connectorEndpoint = port.ConnectorTransport
type connectorStart func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (connectorEndpoint, error)

// One slot belongs to this backend lifetime; the session service is the only
// writer of its state. The adapter's Host and Checks are its wire and check
// operations; boot keeps the parts the service never inspects.
type computerConnector struct {
	connectordesktop.Host
	connectordesktop.Checks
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
}

// connectorParts are the boot parts of one slot the session service never
// inspects: the host guard and concrete owner, the route with its socket
// methods and built renewal scope, and the renewal scope once the slot
// started. Open's ports write each field once, in that order. They move with
// the adapters (P6).
type connectorParts struct {
	guard   *publication.Guard
	owner   *connectorsvc.Service
	route   *ComputerRoute
	methods map[string]desktop.Method
	built   *publication.Renewal
	renewal *publication.Renewal
}
type connectorSlot = session.Slot[*connectorParts]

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
		Settings: s, Gate: s, Home: s, IDs: connectordesktop.IDs{}, Codec: connectordesktop.Codec{LifecycleRoot: validProfilePath}, Parts: s, Journal: s, Observer: s, Checks: s, Verifier: s})
	if err != nil {
		cancel()
		return nil, computerUnavailable()
	}
	s.Host, s.Checks = connectordesktop.Host{Sessions: s.session, Home: s}, connectordesktop.Checks{Sessions: s.session}
	return s, nil
}

// Root ports the session service calls; their root state moves in P10.
func (s *computerConnector) Claim(operation string) error { return s.root.claim(operation) }
func (s *computerConnector) DetachRenewal(parts *connectorParts) {
	if parts != nil {
		_, _ = s.root.root.DetachRenewal(context.Background(), publication.DetachRenewalCommand{Attached: func() *publication.Renewal { return parts.renewal }})
	}
}
func (s *computerConnector) Resumable() bool {
	_, resumable := s.journal.(port.ConnectorResumer)
	return resumable
}
func (s *computerConnector) WithdrawConnector(ctx context.Context, participantID string) error {
	return s.journal.WithdrawConnector(ctx, participantID)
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

// WithApproval inspects the approval behind the current Settings publication
// under its hold.
func (s *computerConnector) WithApproval(ctx context.Context, publication connectordomain.Publication, inspect func(*authority.Approval) error) error {
	current, err := s.root.settingsAuthority(ctx, connectordesktop.PublicationToWire(publication))
	if err != nil {
		return err
	}
	return current.WithCurrent(ctx, inspect)
}

// HoldPublication serializes publication IO with the existing root's host
// admission paths.
func (s *computerConnector) HoldPublication(fn func() error) error {
	_, err := s.root.root.HoldEffects(context.Background(), publication.HoldEffectsCommand{Run: fn})
	return err
}
func (s *computerConnector) Identity() port.ConnectorIdentity {
	return port.ConnectorIdentity{BuildID: BuildID, ProfileID: s.root.peer.ProfileId, BackendGeneration: s.root.peer.BackendGeneration,
		OwnerID: s.root.ownerID, ComputerID: s.root.computerID}
}

// Ledger is the composed mutation ledger of this root.
func (s *computerConnector) Ledger() port.ConnectorLedger {
	if s.mutations == nil || s.mutations.computer != s.root {
		return nil
	}
	return s.mutations
}

// Composition: the shared mutation owner preserves approved write access.
// Shell requires an independently selected producer for the supported native
// build. A ledger of another root refuses every Open.
func (s *computerConnector) Composition() port.ConnectorComposition {
	return port.ConnectorComposition{Write: s.mutations != nil, Shell: s.processes != nil && s.mutations != nil,
		Foreign: s.mutations != nil && s.mutations.computer != s.root}
}
func (s *computerConnector) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	return s.journal.WithSnapshot(ctx, participantID, inspect)
}

// ApprovalGeneration is the Access Store's current approval generation, the
// check's one port that reads the root.
func (s *computerConnector) ApprovalGeneration(ctx context.Context) (uint64, bool, error) {
	status, err := s.root.store.Status(ctx)
	return status.Generation, status.ApprovalPresent, err
}

// Guard builds the slot's host guard; the slot's parts hold it from here on.
func (s *computerConnector) Guard(host port.ConnectorHost, bound connectordomain.Publication, fence uint64) (*connectorParts, port.ConnectorRevocation) {
	guard := publication.NewGuard(s.root.root, &sync.Mutex{}, s.lifetime, host, bound, fence)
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
	renewal := &publication.Renewal{Owner: parts.owner, Publication: slot.Publication(), Host: slot.Host(), Seal: ceiling}
	route.beforeAdmission = func(ctx context.Context) error { return s.root.refreshApproval(ctx, renewal) }
	maps.Copy(methods, s.sessionMethods().SlotMethods(slot))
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
	_, _ = s.root.root.AttachRenewal(context.Background(), publication.AttachRenewalCommand{Renewal: parts.built, Attached: func() { parts.renewal = parts.built }})
}

// Renew is one proactive renewal attempt, bounded to five seconds.
func (s *computerConnector) Renew(ctx context.Context, parts *connectorParts) error {
	_, err := s.root.root.Refresh(ctx, publication.RefreshCommand{Renewal: parts.renewal, Bound: 5 * time.Second})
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

// sessionMethods are the connector session methods over this connector's
// operations.
func (s *computerConnector) sessionMethods() connectordesktop.Session {
	return connectordesktop.Session{Open: s.Open, Close: s.Close, Health: s.session.Health, Polling: s.session.Polling,
		Verify: s.session.Verify, ObserveVerification: s.session.ObserveVerification}
}

// Methods merges the host-pipe methods of the connector's adapters.
func (s *computerConnector) Methods() map[string]desktop.Method {
	if s == nil {
		return nil
	}
	methods := map[string]desktop.Method{"computer.process.audit": s.processAuditMethod()}
	maps.Copy(methods, s.sessionMethods().Methods())
	maps.Copy(methods, s.selfTestMethods())
	return methods
}
