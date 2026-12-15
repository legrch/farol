package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"slices"
	"strconv"
	"sync"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	processinfra "github.com/legrch/farol/modules/computer/infra/process"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

type connectorEndpoint interface {
	Endpoint() connectordomain.Endpoint
	Close(context.Context) error
}
type connectorLaunchPublisher interface {
	PublishLaunch(context.Context, []byte) (string, string, error)
}
type connectorStart func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (connectorEndpoint, error)

// Only a failed pure constructor establishes that publication was not entered.
// Policy failures after Publish may have effects and must not use this receipt.
type connectorOpenBeforePublication struct{ cause error }

func (e *connectorOpenBeforePublication) Error() string { return e.cause.Error() }
func (e *connectorOpenBeforePublication) Unwrap() error { return e.cause }

// Open attempts are bounded per recent window so a launch storm cannot drain
// the finite pools behind them. Those pools remain: each Open and each Close
// claims one ingress operation ID that stays claimed for the backend lifetime
// (no count bound, never evicted; a durable record is deferred). Reconnects of
// one connector generation reuse one durable participant; a new generation or
// backend lifetime admits one more, bounded by the access Store.
const (
	connectorOpenBurst  = 32
	connectorOpenWindow = 10 * time.Minute
)

// One slot belongs to this backend lifetime. It is not endpoint discovery or a
// second authority journal. MCP attachments never construct or replace it.
type computerConnector struct {
	effects   chan struct{}
	root      *ComputerIngress
	journal   port.ConnectorJournal
	lifetime  context.Context
	cancel    context.CancelFunc
	clock     port.Clock
	start     connectorStart
	mutations *SettingsMutationIngress
	processes connectorShellSelection
	// Selected by trusted composition only; nil makes audit text unavailable.
	auditFilter       processsvc.AuditScalarFilter
	auditSlots        chan struct{}
	codexRead         *connectorCodexRead
	selfTests         selfTestRegistry
	current           *connectorSlot
	recentOpens       []time.Time              // claimed Open attempts inside connectorOpenWindow
	closed            *connectorRecoveryOrigin // effects-owned, exact successful Close only
	closedParentID    string                   // exact C7 original, never inferred from stopped state
	closedOperationID string
	closedDigest      string

	// Released by the last clean ordinary Close; effects-owned.
	retained *connectorRetainedParticipant
}
type connectorSlot struct {
	guard                 *connectorHostGuard
	owner                 *connectorsvc.Service
	route                 *ComputerRoute
	endpoint              connectorEndpoint
	opened                connectordomain.Opened
	closing               bool
	closeErr              error
	startupUncertain      bool
	renewalCancel         context.CancelFunc
	renewalDone           chan struct{}
	renewalScope          *connectorRenewalScope
	statusCheckID         string // Socket-only read acknowledgement; never attachment authority.
	expectedStatusCheckID string // Only a first durable C8 dispatch can arm it.
	statusSendRecorded    bool   // Durable Send acknowledgement for the armed status check.
	checkParentID         string // exact original C8 UUID of the check armed in this slot
	challengeDigest       string // original constructor challenge, not caller input

	// Known only after a successful Open; a clean ordinary Close retains it.
	participant *connectorRetainedParticipant
}

// A clean ordinary Close keeps the slot's known live durable participant for
// the next Open of the SAME connector generation in this backend lifetime, so
// reconnects do not admit one participant each. The generation is the exact
// Settings connector generation and consent receipt plus a participant seal
// derived from current approval that equals the retained one; time is not part
// of it. Anything else, owner stop, a failed slot and shutdown revoke instead.
// Volatile liveness is never retained: a later owner must Resume through its
// own host guard. A restart starts a new backend lifetime and a new participant.
type connectorRetainedParticipant struct {
	generation  string
	publication connectordomain.Publication
	admission   authority.Admission
	identity    authority.ParticipantAdmission
	seal        authority.Participant
	revokeErr   error // one revocation attempt was not acknowledged; never retried
}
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
func (g *connectorHostGuard) close() { g.mu.Lock(); g.closed = true; g.mu.Unlock() }

func newComputerConnector(ctx context.Context, root *ComputerIngress, journal port.ConnectorJournal, clock port.Clock, start connectorStart) (*computerConnector, error) {
	if ctx == nil || ctx.Err() != nil || root == nil || journal == nil || clock == nil || start == nil {
		return nil, computerUnavailable()
	}
	lifetime, cancel := context.WithCancel(ctx)
	return &computerConnector{root: root, journal: journal, lifetime: lifetime, cancel: cancel, clock: clock, start: start, effects: make(chan struct{}, 1), auditSlots: make(chan struct{}, 2), auditFilter: processinfra.NewScalarFilter()}, nil
}

func (s *computerConnector) enter(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return computerUnavailable()
	}
	select {
	case s.effects <- struct{}{}:
		return nil
	case <-ctx.Done():
		return computerUnavailable()
	}
}

// Open is reachable only on the inherited host pipe. Its caller supplies exact
// acknowledged settings provenance, never workspaces/capabilities or execution IDs.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.effects }()
	// Consume an automatic attempt before any refusal; another operation ID or
	// a later ledger observation cannot reopen the same recovery opportunity.
	// Any new admission attempt retires the prior negative presentation, even
	// when this attempt is refused before publication. Recovery correlation
	// retains its existing one-shot consumption rules.
	if s.closed != nil {
		s.closed.ownerStopped = false
	}
	origin, recoveryErr := s.consumeRecovery(in)
	if recoveryErr != nil {
		return nil, recoveryErr
	}
	if ctx == nil || ctx.Err() != nil || s.lifetime.Err() != nil || desktop.ValidateValue("ComputerConnectorOpen", in) != nil || s.current != nil || s.retained != nil && s.retained.revokeErr != nil || !s.openAttemptAvailable() {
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
	s.recentOpens = append(s.recentOpens, s.clock.Now())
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
	slot := &connectorSlot{guard: guard, startupUncertain: true}
	if in.ChallengeSha256 != nil {
		slot.challengeDigest = *in.ChallengeSha256
	}
	ids := make([]string, 5)
	for i := range ids {
		ids[i], err = desktop.NewID()
		if err != nil {
			guard.close()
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
	resume, err := s.selectRetained(ctx, in, &launch)
	if err != nil {
		guard.close()
		return nil, err
	}
	if in.ChallengeSha256 != nil {
		value, decodeErr := hex.DecodeString(*in.ChallengeSha256)
		if decodeErr != nil || len(value) != len(launch.VerificationChallenge) {
			guard.close()
			return nil, computerUnavailable()
		}
		copy(launch.VerificationChallenge[:], value)
	}
	slot.owner, err = connectorsvc.New(&sync.Mutex{}, s.journal, guard, s.clock, launch)
	if err != nil {
		guard.close()
		return nil, &connectorOpenBeforePublication{cause: err}
	}
	if origin != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			guard.close()
			return nil, err
		}
	}
	// A manual Open also retires the old recovery opportunity. It still uses
	// the ordinary retained-observation route, even with an unsettled ledger.
	if origin == nil {
		s.closed = nil
	}
	s.current = slot // Retain the slot before the first possible publication.
	if resume {
		// The identity now belongs to this slot: its own Close settles it.
		s.retained = nil
		err = slot.owner.Resume(ctx)
	} else {
		err = slot.owner.Publish(ctx)
	}
	if err != nil {
		guard.close()
		return nil, err
	}
	ceiling, err := slot.owner.ExecutionCeiling(ctx) // written: every failure below is unknown
	if err != nil {
		guard.close()
		return nil, connectorsvc.AfterPublication(err)
	}
	slot.route, err = computerRoute(s.journal, slot.owner, execution.Ceiling{Participant: ceiling.Participant, Approval: ceiling.Approval}, s.root.native, s.clock)
	if err != nil {
		guard.close()
		return nil, connectorsvc.AfterPublication(err)
	}
	binding := connectordomain.Binding{BuildID: host.BuildID, ProfileID: host.ProfileID, BackendGeneration: host.BackendGeneration, RuntimeID: host.RuntimeID, ConnectorGeneration: in.ConnectorGeneration}
	methods := slot.route.Methods(s.root.peer)
	renewal := &connectorRenewalScope{guard: guard, owner: slot.owner, seal: *ceiling}
	slot.route.beforeAdmission = func(ctx context.Context) error { return s.root.refreshApproval(ctx, renewal) }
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
			guard.close()
			return nil, connectorsvc.AfterPublication(err)
		}
	}
	slot.endpoint, err = s.start(s.lifetime, connectordesktop.BindingToWire(binding), methods)
	if err != nil || slot.endpoint == nil {
		guard.close()
		return nil, connectorsvc.AfterPublication(errors.Join(computerUnavailable(), err))
	}
	endpoint := slot.endpoint.Endpoint()
	if endpoint.Binding != binding || desktop.ValidateValue("ComputerConnectorEndpoint", connectordesktop.EndpointToWire(endpoint)) != nil {
		guard.close()
		return nil, connectorsvc.AfterPublication(computerUnavailable())
	}
	slot.opened = connectordomain.Opened{Endpoint: endpoint, AdmissionOperationID: operation, Execution: connectordomain.Execution{OwnerID: approval.OwnerID, SessionID: launch.Admission.SessionID, TaskID: launch.Admission.TaskID, TaskEpoch: "1", ParticipantID: launch.Participant.ParticipantID, TurnID: ids[4], Generation: "1"}}
	if readSeal != nil {
		value := connectordesktop.CodexReadFromWire(readSeal.selection)
		slot.opened.CodexRead = &value
	}
	if in.LifecycleRoot != nil {
		if origin != nil {
			if err = s.checkRecovery(ctx, origin); err != nil {
				guard.close()
				return nil, connectorsvc.AfterPublication(err)
			}
		}
		publisher, ok := slot.endpoint.(connectorLaunchPublisher)
		if !ok {
			guard.close()
			return nil, connectorsvc.AfterPublication(computerUnavailable())
		}
		launch := struct {
			Schema          string                       `json:"schema"`
			Opened          wire.ComputerConnectorOpened `json:"opened"`
			LifecycleRoot   string                       `json:"lifecycleRoot"`
			ChallengeSHA256 string                       `json:"challengeSha256"`
		}{"farol-go-connector/1", connectordesktop.OpenedToWire(slot.opened), *in.LifecycleRoot, *in.ChallengeSha256}
		data, encodeErr := json.Marshal(launch)
		if encodeErr != nil {
			guard.close()
			return nil, connectorsvc.AfterPublication(errors.Join(computerUnavailable(), encodeErr))
		}
		file, digest, publishErr := publisher.PublishLaunch(ctx, append(data, '\n'))
		if publishErr != nil {
			guard.close()
			return nil, connectorsvc.AfterPublication(publishErr)
		}
		slot.opened.LaunchFile, slot.opened.LaunchSHA256 = &file, &digest
		if desktop.ValidateValue("ComputerConnectorOpened", connectordesktop.OpenedToWire(slot.opened)) != nil {
			guard.close()
			return nil, connectorsvc.AfterPublication(computerUnavailable())
		}
	}
	// Late settings withdrawal or request loss cannot publish a usable endpoint.
	if _, err = slot.owner.Reconnect(ctx); err != nil {
		guard.close()
		return nil, connectorsvc.AfterPublication(err)
	}
	if origin != nil {
		if err = s.checkRecovery(ctx, origin); err != nil {
			guard.close()
			return nil, connectorsvc.AfterPublication(err)
		}
	}
	slot.startupUncertain = false
	slot.participant = &connectorRetainedParticipant{generation: in.ConnectorGeneration, publication: guard.publication,
		admission: launch.Admission, identity: launch.Participant, seal: ceiling.Participant.Clone()}
	s.root.mu.Lock()
	s.root.renewal = renewal
	slot.renewalScope = renewal
	s.root.mu.Unlock()
	s.startRenewal(slot, renewal)
	result := connectordesktop.OpenedToWire(slot.opened)
	return &result, nil
}

// selectRetained decides, before the owner is constructed, whether this Open
// resumes the retained participant. On a match it rewrites launch to the
// retained identity; the turn correlation stays fresh. A retained participant
// that is no longer live needs nothing. A live one of another generation is
// revoked ONCE before a new admission; an unacknowledged revocation refuses
// this and every later Open, as an unknown Close does.
func (s *computerConnector) selectRetained(ctx context.Context, in wire.ComputerConnectorOpen, launch *port.ConnectorLaunch) (bool, error) {
	r := s.retained
	if r == nil {
		return false, nil
	}
	live := false
	if err := s.journal.WithSnapshot(ctx, r.seal.ParticipantID, func(v port.AccessSnapshot) error {
		live = v.Participant != nil && authority.SameParticipantCeiling(*v.Participant, r.seal)
		return nil
	}); err != nil {
		return false, err
	}
	if !live {
		s.retained = nil
		return false, nil
	}
	candidate := *launch
	candidate.Admission.Identity, candidate.Admission.AuthorityID = r.admission.Identity, r.admission.AuthorityID
	candidate.Participant.ParticipantID = r.identity.ParticipantID
	if in.ConnectorGeneration == r.generation && connectordesktop.PublicationFromWire(in.Publication) == r.publication {
		if g, err := authority.Derive(candidate.Approval, candidate.Admission, s.clock.Now()); err == nil {
			if p, err := authority.Create(*g, candidate.Participant); err == nil && authority.SameParticipantCeiling(*p, r.seal) {
				*launch = candidate
				return true, nil
			}
		}
	}
	if err := s.journal.WithdrawConnector(ctx, r.seal.ParticipantID); err != nil {
		r.revokeErr = err
		return false, err
	}
	s.retained = nil
	return false, nil
}

// openAttemptAvailable forgets claimed attempts older than the window and
// reports whether another fits. A clock that moved backwards keeps an attempt
// (a negative age is inside the window), so it can only delay, never widen.
func (s *computerConnector) openAttemptAvailable() bool {
	now := s.clock.Now()
	kept := s.recentOpens[:0]
	for _, at := range s.recentOpens {
		if now.Sub(at) < connectorOpenWindow {
			kept = append(kept, at)
		}
	}
	s.recentOpens = kept
	return len(kept) < connectorOpenBurst
}

func (s *computerConnector) closeSlot(ctx context.Context, originalStopParent string) error {
	return s.closeSlotRetaining(ctx, originalStopParent, false)
}

// retain releases a clean slot's participant for the next Open of the same
// connector generation instead of revoking it; see connectorRetainedParticipant.
func (s *computerConnector) closeSlotRetaining(ctx context.Context, originalStopParent string, retain bool) error {
	slot := s.current
	if slot == nil {
		return nil
	}
	if slot.closing {
		return slot.closeErr
	}
	slot.closing = true
	slot.guard.close() // Negative authority precedes all shutdown IO.
	s.root.mu.Lock()
	if s.root.renewal == slot.renewalScope {
		s.root.renewal = nil
	}
	s.root.mu.Unlock()
	var failures []error
	if slot.renewalCancel != nil {
		slot.renewalCancel()
		select {
		case <-slot.renewalDone:
		case <-ctx.Done():
			failures = append(failures, ctx.Err())
		}
	}
	if slot.startupUncertain {
		failures = append(failures, computerUnavailable())
	}
	if slot.endpoint != nil {
		failures = append(failures, slot.endpoint.Close(ctx))
	}
	released := false
	if _, resumable := s.journal.(port.ConnectorResumer); !resumable {
		retain = false
	}
	if slot.owner != nil {
		switch {
		case originalStopParent != "":
			failures = append(failures, slot.owner.WithdrawOriginalStop(ctx, originalStopParent))
		// Release only when every earlier close step acknowledged; otherwise
		// the one durable revocation attempt below is kept, as before.
		case retain && slot.participant != nil && errors.Join(failures...) == nil && slot.owner.Release(ctx) == nil:
			released = true
		default:
			failures = append(failures, slot.owner.Withdraw(ctx))
		}
	}
	slot.closeErr = errors.Join(failures...)
	if slot.closeErr == nil {
		s.current = nil
		if released {
			s.retained = slot.participant
		}
	}
	return slot.closeErr
}
func (s *computerConnector) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.effects }()
	if ctx == nil || ctx.Err() != nil || desktop.ValidateValue("ComputerConnectorClose", in) != nil || s.current == nil || s.current.opened.Endpoint.Binding != connectordesktop.BindingFromWire(in.Binding) {
		return nil, computerUnavailable()
	}
	parent := ""
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
		validator, ok := s.root.store.(interface {
			ValidateOriginalStopConnector(context.Context, string, string, string, string, string) error
		})
		if !ok || validator.ValidateOriginalStopConnector(ctx, parent, in.Binding.BuildId,
			in.Binding.BackendGeneration, in.Binding.RuntimeId, in.Binding.ConnectorGeneration) != nil {
			return nil, computerUnavailable()
		}
	} else {
		reader, ok := s.root.store.(interface {
			StopStatus(context.Context) (accessrepo.StopState, error)
		})
		if !ok {
			return nil, computerUnavailable()
		}
		state, err := reader.StopStatus(ctx)
		if err != nil || state.Restricted {
			return nil, computerUnavailable()
		}
	}
	if err := s.root.claim(operation); err != nil {
		return nil, err
	}
	slot := s.current
	if err := s.closeSlotRetaining(ctx, parent, parent == "" && in.Reason == nil); err != nil {
		return nil, err
	}
	s.closed = &connectorRecoveryOrigin{binding: connectordesktop.BindingFromWire(in.Binding), publication: slot.guard.publication, owner: s.root.ownerID, computer: s.root.computerID, ledger: s.mutations}
	// The original endpoint close and journal withdrawal already acknowledged.
	// Presentation refusal can hide stopped health, never erase that Close.
	if in.Reason != nil && *in.Reason == "owner_stop" && slot.owner.ConfirmOwnerStop(ctx) == nil {
		s.closed.ownerStopped = true
		s.closed.retiredOwner = slot.owner
	}
	disposition := s.recoveryDisposition(ctx, s.closed, false)
	result := &wire.ComputerConnectorClosed{Binding: in.Binding, Closed: true, Recovery: &disposition}
	bytes, err := json.Marshal(result)
	if err != nil {
		return nil, computerUnavailable()
	}
	d := sha256.Sum256(bytes)
	s.closedParentID, s.closedOperationID, s.closedDigest = parent, operation, hex.EncodeToString(d[:])
	return result, nil
}

// CurrentStopBinding captures the active original Go connector before C7
// durable Stop admission. It exposes no endpoint token or new host authority.
func (s *computerConnector) CurrentStopBinding(ctx context.Context) (connectorsvc.StopConnectorBinding, error) {
	if err := s.enter(ctx); err != nil {
		return connectorsvc.StopConnectorBinding{}, err
	}
	defer func() { <-s.effects }()
	if s.current == nil || s.current.closing || s.current.startupUncertain ||
		s.current.opened.Endpoint.Binding.RuntimeID == "" {
		return connectorsvc.StopConnectorBinding{}, computerUnavailable()
	}
	b := s.current.opened.Endpoint.Binding
	return connectorsvc.StopConnectorBinding{BuildID: b.BuildID, BackendGeneration: b.BackendGeneration,
		RuntimeID: b.RuntimeID, ConnectorGeneration: b.ConnectorGeneration}, nil
}

// VerifyOriginalClose proves the ORIGINAL Go close acknowledgement retained
// by this endpoint owner. It does not replay Close or infer success from idle.
func (s *computerConnector) VerifyOriginalClose(ctx context.Context, parentID, operationID, receiptDigest, backendGeneration, runtimeID string) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer func() { <-s.effects }()
	if parentID == "" || operationID == "" || receiptDigest == "" ||
		s.closed == nil || s.current != nil || s.closedParentID != parentID ||
		s.closedOperationID != operationID || s.closedDigest != receiptDigest ||
		s.closed.binding.BackendGeneration != backendGeneration ||
		s.closed.binding.RuntimeID != runtimeID {
		return computerUnavailable()
	}
	return nil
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
	s.cancel() // Negative liveness precedes even waiting for another effect.
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer func() { <-s.effects }()
	err := s.closeSlot(ctx, "")
	// A backend lifetime never hands its participant to the next one. An
	// earlier unacknowledged revocation is reported, never retried.
	if r := s.retained; r != nil {
		if r.revokeErr == nil {
			if r.revokeErr = s.journal.WithdrawConnector(ctx, r.seal.ParticipantID); r.revokeErr == nil {
				s.retained = nil
			}
		}
		err = errors.Join(err, r.revokeErr)
	}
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
