package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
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
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type connectorEndpoint = port.ConnectorTransport
type connectorStart func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (connectorEndpoint, error)

// Only a failed pure constructor establishes that publication was not entered.
// Policy failures after Publish may have effects and must not use this receipt.
type connectorOpenBeforePublication struct{ cause error }

func (e *connectorOpenBeforePublication) Error() string { return e.cause.Error() }
func (e *connectorOpenBeforePublication) Unwrap() error { return e.cause }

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
// inspects: the concrete host guard and owner, the route and the renewal
// scope. They move with Open (P5) and the adapters (P6).
type connectorParts struct {
	guard   *connectorHostGuard
	owner   *connectorsvc.Service
	route   *ComputerRoute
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
	s.session, err = session.New(session.Dependencies[*connectorParts]{Lifetime: lifetime, Cancel: cancel, Admission: admission.New(), Clock: clock, Root: s,
		OriginalStop: originalStop, Restriction: restriction, Unavailable: computerUnavailable})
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

// Root ports the session service calls; their state moves in P5 and P10.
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
	return s.recoveryDisposition(ctx, &closed, false)
}

// Open is reachable only on the inherited host pipe. Its caller supplies exact
// acknowledged settings provenance, never workspaces/capabilities or execution IDs.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	scope, err := s.enter(ctx)
	if err != nil {
		return nil, err
	}
	defer scope.Leave()
	// Consume an automatic attempt before any refusal; another operation ID or
	// a later ledger observation cannot reopen the same recovery opportunity.
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication. Recovery correlation
	// retains its existing one-shot consumption rules.
	scope.RetireOwnerStopPresentation()
	origin, recoveryErr := s.consumeRecovery(scope, in)
	if recoveryErr != nil {
		return nil, recoveryErr
	}
	if ctx == nil || ctx.Err() != nil || s.lifetime.Err() != nil || desktop.ValidateValue("ComputerConnectorOpen", in) != nil || scope.Current() != nil || scope.RetainedRevocationUnknown() || !scope.OpenAttemptAvailable() {
		return nil, computerUnavailable()
	}
	if s.mutations != nil && s.mutations.computer != s.root {
		return nil, computerUnavailable()
	}
	if in.LifecycleRoot != nil && (in.ChallengeSha256 == nil || !validProfilePath(*in.LifecycleRoot)) {
		return nil, computerUnavailable()
	}
	if err := s.root.claim(operation); err != nil {
		return nil, err
	}
	scope.RecordOpenAttempt()
	// A genuinely new Open may follow long idle or a confirmed Close. Join the
	// same standing Settings consent before acquiring the publication IO gate;
	// renewal owns that gate itself. Exact publication is checked again below.
	if _, err := s.root.settingsAuthority(ctx, in.Publication); err != nil {
		return nil, err
	}
	if err := s.root.refreshCurrentApproval(ctx); err != nil {
		return nil, err
	}
	// Serialize publication IO with the existing root's host admission paths.
	s.root.effects.Lock()
	defer s.root.effects.Unlock()
	current, err := s.root.settingsAuthority(ctx, in.Publication)
	if err != nil {
		return nil, err
	}
	var approval authority.Approval
	if err = current.WithCurrent(ctx, func(value *authority.Approval) error {
		if value == nil {
			return computerUnavailable()
		}
		approval = value.Clone()
		return nil
	}); err != nil {
		return nil, err
	}
	if origin != nil {
		if err = s.reserveRecovery(ctx, origin); err != nil {
			return nil, err
		}
		defer s.releaseRecovery(origin)
	}
	generation, err := strconv.ParseUint(in.ConnectorGeneration, 10, 64)
	if err != nil || generation == 0 {
		return nil, computerUnavailable()
	}
	fence, _ := strconv.ParseUint(in.Publication.Fence, 10, 64)
	host := port.ConnectorHost{ProfileID: s.root.peer.ProfileId, BackendGeneration: s.root.peer.BackendGeneration, BuildID: BuildID, RuntimeID: in.RuntimeId, ConnectorGeneration: generation, LaunchDigest: in.LaunchDigest}
	guard := &connectorHostGuard{root: s.root, lifetime: s.lifetime, host: host, publication: connectordesktop.PublicationFromWire(in.Publication), fence: fence}
	spec := session.SlotSpec[*connectorParts]{Guard: guard, Host: host, Publication: guard.publication, Attachment: &connectorParts{guard: guard}}
	if in.ChallengeSha256 != nil {
		spec.ChallengeDigest = *in.ChallengeSha256
	}
	ids := make([]string, 5)
	for i := range ids {
		ids[i], err = desktop.NewID()
		if err != nil {
			guard.Close()
			return nil, err
		}
	}
	// The shared mutation owner preserves approved write access. Shell requires
	// an independently selected producer for the supported native build.
	policy := authority.Policy{FilePolicy: approval.FilePolicy, ExcludedPaths: approval.Clone().ExcludedPaths, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: approval.ExpiresAt}
	if s.processes != nil && s.mutations != nil {
		policy.Commands = approval.Commands
	}
	for _, workspace := range approval.Workspaces {
		access := authority.ReadAccess
		if s.mutations != nil {
			access = workspace.Access
		}
		policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: workspace.WorkspaceID, Root: workspace.Root, Mode: authority.Subtree, Access: access})
	}
	for _, capability := range approval.Capabilities {
		if capability == authority.List || capability == authority.Read || capability == authority.Search || capability == authority.Verify || capability == authority.Write && s.mutations != nil || capability == authority.Shell && s.processes != nil && s.mutations != nil {
			policy.Capabilities = append(policy.Capabilities, capability)
		}
	}
	launch := port.ConnectorLaunch{Host: host, Approval: approval, TurnCorrelation: ids[4],
		Admission:   authority.Admission{Identity: authority.Identity{OwnerID: approval.OwnerID, SessionID: ids[0], TaskID: ids[1], TaskEpoch: 1}, AuthorityID: ids[2], ComputerID: approval.ComputerID, ComputerGeneration: approval.Generation, Policy: policy},
		Participant: authority.ParticipantAdmission{ParticipantID: ids[3], Role: authority.Main, MutationOwnership: authority.NoOwnership}}
	if slices.Contains(policy.Capabilities, authority.Write) {
		// Existing Computer write-ownership policy, not Task/Chat membership.
		launch.Participant.MutationOwnership = authority.TaskOwnership
	}
	resume, err := s.selectRetained(ctx, scope, in, &launch)
	if err != nil {
		guard.Close()
		return nil, err
	}
	if in.ChallengeSha256 != nil {
		value, decodeErr := hex.DecodeString(*in.ChallengeSha256)
		if decodeErr != nil || len(value) != len(launch.VerificationChallenge) {
			guard.Close()
			return nil, computerUnavailable()
		}
		copy(launch.VerificationChallenge[:], value)
	}
	parts := spec.Attachment
	parts.owner, err = connectorsvc.New(&sync.Mutex{}, s.journal, guard, s.clock, launch)
	if err != nil {
		guard.Close()
		return nil, &connectorOpenBeforePublication{cause: err}
	}
	spec.Owner, spec.Attachment = parts.owner, parts
	if origin != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			guard.Close()
			return nil, err
		}
	}
	// A manual Open also retires the old recovery opportunity. It still uses
	// the ordinary retained-observation route, even with an unsettled ledger.
	if origin == nil {
		scope.ForgetClosed()
	}
	slot := scope.InstallSlot(spec) // Retain the slot before the first possible publication.
	if resume {
		// The identity now belongs to this slot: its own Close settles it.
		scope.ForgetRetained()
		err = parts.owner.Resume(ctx)
	} else {
		err = parts.owner.Publish(ctx)
	}
	if err != nil {
		guard.Close()
		return nil, err
	}
	ceiling, err := parts.owner.ExecutionCeiling(ctx) // written: every failure below is unknown
	if err != nil {
		guard.Close()
		return nil, connectordomain.AfterPublication(err)
	}
	parts.route, err = computerRoute(s.journal, parts.owner, execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, s.root.native, s.clock)
	if err != nil {
		guard.Close()
		return nil, connectordomain.AfterPublication(err)
	}
	binding := connectordomain.Binding{BuildID: host.BuildID, ProfileID: host.ProfileID, BackendGeneration: host.BackendGeneration, RuntimeID: host.RuntimeID, ConnectorGeneration: in.ConnectorGeneration}
	methods := parts.route.Methods(s.root.peer)
	renewal := &connectorRenewalScope{guard: guard, owner: parts.owner, seal: *ceiling}
	parts.route.beforeAdmission = func(ctx context.Context) error { return s.root.refreshApproval(ctx, renewal) }
	methods["computer.connector.verify"] = s.verificationMethod(slot)
	methods["computer.connector.catalogueverify"] = s.catalogueVerificationMethod(slot)
	methods["computer.connector.verification"] = s.verificationObservationMethodFor(slot)
	readSeal := s.codexReadSeal(slot)
	if readSeal != nil {
		methods[selectedCodexReadMethod] = s.selectedCodexReadRoute(slot, readSeal)
	}
	if s.mutations != nil {
		for name, method := range s.mutationMethods(slot) {
			methods[name] = method
		}
		if s.processes != nil {
			for name, method := range s.processMethods(slot, s.processes) {
				methods[name] = method
			}
		}
	}
	if origin != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			guard.Close()
			return nil, connectordomain.AfterPublication(err)
		}
	}
	transport, err := s.start(s.lifetime, connectordesktop.BindingToWire(binding), methods)
	scope.AttachTransport(transport)
	if err != nil || transport == nil {
		guard.Close()
		return nil, connectordomain.AfterPublication(errors.Join(computerUnavailable(), err))
	}
	endpoint := transport.Endpoint()
	if endpoint.Binding != binding || desktop.ValidateValue("ComputerConnectorEndpoint", connectordesktop.EndpointToWire(endpoint)) != nil {
		guard.Close()
		return nil, connectordomain.AfterPublication(computerUnavailable())
	}
	opened := connectordomain.Opened{Endpoint: endpoint, AdmissionOperationID: operation, Execution: connectordomain.Execution{OwnerID: approval.OwnerID, SessionID: launch.Admission.SessionID, TaskID: launch.Admission.TaskID, TaskEpoch: "1", ParticipantID: launch.Participant.ParticipantID, TurnID: ids[4], Generation: "1"}}
	if readSeal != nil {
		value := connectordesktop.CodexReadFromWire(readSeal.selection)
		opened.CodexRead = &value
	}
	scope.RecordOpened(opened)
	if in.LifecycleRoot != nil {
		if origin != nil {
			if err = s.checkRecovery(ctx, origin); err != nil {
				guard.Close()
				return nil, connectordomain.AfterPublication(err)
			}
		}
		launch := struct {
			Schema          string                       `json:"schema"`
			Opened          wire.ComputerConnectorOpened `json:"opened"`
			LifecycleRoot   string                       `json:"lifecycleRoot"`
			ChallengeSHA256 string                       `json:"challengeSha256"`
		}{"farol-go-connector/1", connectordesktop.OpenedToWire(slot.Opened()), *in.LifecycleRoot, *in.ChallengeSha256}
		data, encodeErr := json.Marshal(launch)
		if encodeErr != nil {
			guard.Close()
			return nil, connectordomain.AfterPublication(errors.Join(computerUnavailable(), encodeErr))
		}
		file, digest, publishErr := transport.PublishLaunch(ctx, append(data, '\n'))
		if publishErr != nil {
			guard.Close()
			return nil, connectordomain.AfterPublication(publishErr)
		}
		scope.RecordLaunch(file, digest)
		if desktop.ValidateValue("ComputerConnectorOpened", connectordesktop.OpenedToWire(slot.Opened())) != nil {
			guard.Close()
			return nil, connectordomain.AfterPublication(computerUnavailable())
		}
	}
	// Late settings withdrawal or request loss cannot publish a usable endpoint.
	if _, err = parts.owner.Reconnect(ctx); err != nil {
		guard.Close()
		return nil, connectordomain.AfterPublication(err)
	}
	if origin != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			guard.Close()
			return nil, connectordomain.AfterPublication(err)
		}
	}
	scope.MarkStarted()
	scope.RecordParticipant(session.Participant{Generation: in.ConnectorGeneration, Publication: guard.publication,
		Admission: launch.Admission, Identity: launch.Participant, Seal: ceiling.Participant.Clone()})
	s.root.mu.Lock()
	s.root.renewal = renewal
	parts.renewal = renewal
	s.root.mu.Unlock()
	s.startRenewal(scope, renewal)
	result := connectordesktop.OpenedToWire(slot.Opened())
	return &result, nil
}

// selectRetained decides, before the owner is constructed, whether this Open
// resumes the retained participant. On a match it rewrites launch to the
// retained identity; the turn correlation stays fresh. A retained participant
// that is no longer live needs nothing. A live one of another generation is
// revoked ONCE before a new admission; an unacknowledged revocation refuses
// this and every later Open, as an unknown Close does.
func (s *computerConnector) selectRetained(ctx context.Context, scope *connectorScope, in wire.ComputerConnectorOpen, launch *port.ConnectorLaunch) (bool, error) {
	r, retained := scope.Retained()
	if !retained {
		return false, nil
	}
	live := false
	if err := s.journal.WithSnapshot(ctx, r.Seal.ParticipantID, func(v port.AccessSnapshot) error {
		live = v.Participant != nil && authority.SameParticipantCeiling(*v.Participant, r.Seal)
		return nil
	}); err != nil {
		return false, err
	}
	if !live {
		scope.ForgetRetained()
		return false, nil
	}
	candidate := *launch
	candidate.Admission.Identity, candidate.Admission.AuthorityID = r.Admission.Identity, r.Admission.AuthorityID
	candidate.Participant.ParticipantID = r.Identity.ParticipantID
	if in.ConnectorGeneration == r.Generation && connectordesktop.PublicationFromWire(in.Publication) == r.Publication {
		if g, err := authority.Derive(candidate.Approval, candidate.Admission, s.clock.Now()); err == nil {
			if p, err := authority.Create(*g, candidate.Participant); err == nil && authority.SameParticipantCeiling(*p, r.Seal) {
				*launch = candidate
				return true, nil
			}
		}
	}
	if err := s.journal.WithdrawConnector(ctx, r.Seal.ParticipantID); err != nil {
		scope.RecordRetainedRevocationFailure(err)
		return false, err
	}
	scope.ForgetRetained()
	return false, nil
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
			var beforePublication *connectorOpenBeforePublication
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
