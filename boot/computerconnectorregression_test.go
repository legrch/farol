package boot

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Real root/connector policy with injected stores, endpoint and native ports.
// These cases do not start an app, backend process, socket or provider.
func TestComputerConnectorReadOnlyProfileWithMutationOwner(t *testing.T) {
	s, access, reads, endpoint, in := newConnectorFixture(t)
	deps, records, writes := chatMutationDependencies()
	var err error
	s.mutations, err = settingsMutationIngress(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Open(context.Background(), "read-only-open", in)
	if err != nil {
		t.Fatal("read-only connector failed with installed mutation owner", err)
	}
	ceiling, err := s.slotNow().Attachment().owner.ExecutionCeiling(context.Background())
	if err != nil || ceiling.Participant.MutationOwnership != authority.NoOwnership {
		t.Fatal("read-only participant gained mutation ownership", err)
	}
	if result := connectorListFixture(t, endpoint.methods, out); result.Status != "ok" || reads.calls != 1 || access.publications != 1 {
		t.Fatal("read-only connector did not list its approved workspace", result)
	}
	if result, err := s.mutate(context.Background(), s.slotNow(), "denied-write", "call", connectorWriteFixture()); err == nil || result != nil || records.admits != 0 || writes.calls != 0 {
		t.Fatal("read-only connector gained write authority", result, err)
	}
	if s.mutations.freezeForRetirement() != nil || s.Shutdown() != nil {
		t.Fatal("settled read-only connector did not retire")
	}
}

func TestComputerConnectorConstructorRefusalDoesNotPoisonRetirement(t *testing.T) {
	s, journal, _, endpoint, in := newConnectorFixture(t)
	journal.clock.now = journal.approval.ExpiresAt.Add(time.Second)
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	method := s.Methods()["computer.connector.open"]
	request := desktop.Request{RequestID: "request", OperationID: "expired-open", Body: body}
	out, err := method.Handle(context.Background(), request)
	if err != nil || out == nil || out.Status != "refused" || out.Code != "connector_open_refused_before_publication" || len(out.Data) != 0 {
		t.Fatal("pure constructor refusal lost exact phase", out, err)
	}
	if journal.publications != 0 || endpoint.methods != nil || s.slotNow() != nil || s.root.claims().State(request.OperationID) == fence.Absent {
		t.Fatal("constructor refusal published or discarded its consumed operation")
	}
	if duplicate, err := method.Handle(context.Background(), request); err == nil && duplicate != nil && (duplicate.Status == "ok" || duplicate.Code == "connector_open_refused_before_publication") {
		t.Fatal("consumed operation was replayed", duplicate)
	}
	if s.Shutdown() != nil || journal.withdrawals != 0 || endpoint.closes != 0 {
		t.Fatal("known constructor refusal poisoned retirement or invented cleanup")
	}
}

// A publication that may have committed is never a refusal: the handler passes
// the failure through untouched and the real server reports it as unknown.
func TestComputerConnectorLostPublicationNeverClaimsConstructorRefusal(t *testing.T) {
	s, journal, _, _, in := newConnectorFixture(t)
	journal.lost = true
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "lost-open", Body: body})
	if out != nil || err == nil || failure.Of(err) != failure.Unknown {
		t.Fatal("lost publication was not passed through as an unclassified-or-unknown failure", out, err)
	}
	if journal.publications != 1 || s.slotNow() == nil || !s.slotNow().StartupUncertain() || s.Shutdown() == nil {
		t.Fatal("lost publication did not retain its original uncertainty")
	}

	for name, setup := range map[string]func(*connectorJournalFixture){
		"lost reply":      func(j *connectorJournalFixture) { j.lost = true },
		"failed readback": func(j *connectorJournalFixture) { j.readbackErr = errors.New("readback failed after commit") },
	} {
		s, journal, _, _, in := newConnectorFixture(t)
		setup(journal)
		methods := map[string]desktop.Method{"computer.connector.open": s.Methods()["computer.connector.open"]}
		peer := taskWireTestConnectMethods(t, methods, wire.Context{ProfileId: s.root.peer.ProfileId, BackendGeneration: s.root.peer.BackendGeneration})
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		response := peer.call("computer.connector.open", "wire-open", string(raw))
		if response.Result == nil || response.Result.Status != "unknown" || response.Result.Code == nil || *response.Result.Code != "owner_outcome_unknown" {
			t.Fatal(name, "server did not report the possibly committed publication as unknown", response.Result, response.Error)
		}
		if journal.publications != 1 || s.slotNow() == nil || !s.slotNow().StartupUncertain() {
			t.Fatal(name, "uncertainty was not retained")
		}
	}
}

// After Admit succeeded a readback failure may not become a refusal, and the
// cause the journal reported stays reachable through the failure.
func TestComputerConnectorFailedReadbackAfterAdmitIsUnknownWithItsCause(t *testing.T) {
	s, journal, _, _, in := newConnectorFixture(t)
	readback := errors.New("readback failed after commit")
	journal.readbackErr = readback
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "readback-open", Body: body})
	if out != nil || err == nil || failure.Of(err) != failure.Unknown || !errors.Is(err, readback) {
		t.Fatal("failed readback was not unknown with its cause", out, err)
	}
	var coded *authority.Failure
	if !errors.As(err, &coded) || coded.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("missing publication code", err)
	}
}

// A refusal the journal returns before it attempts Admit proves nothing was
// published, so it stays the clean wire refusal it always was.
func TestComputerConnectorPreAdmitRefusalStaysRefused(t *testing.T) {
	s, journal, _, _, in := newConnectorFixture(t)
	journal.preAdmitErr = authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "pre-admit-open", Body: body})
	if err != nil || out == nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatal("pre-Admit refusal changed class", out, err)
	}
	if journal.publications != 1 {
		t.Fatal("journal was not reached exactly once", journal.publications)
	}
}

// The Open request can be cancelled after the participant was written, inside
// the endpoint start that still returns a valid endpoint. The reconnect step then
// fails with a cancelled request, which alone is a refusal, but here the
// publication already happened: the outcome is unknown and startup stays uncertain.
func TestComputerConnectorCancelAfterPublicationIsUnknownButBeforeIsRefused(t *testing.T) {
	s, journal, _, endpoint, in := newConnectorFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := s.start
	s.start = func(lifetime context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		cancel()
		return start(lifetime, binding, methods)
	}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	method := s.Methods()["computer.connector.open"]
	out, err := method.Handle(ctx, desktop.Request{RequestID: "request", OperationID: "cancel-open", Body: body})
	if out != nil || err == nil || failure.Of(err) != failure.Unknown {
		t.Fatal("cancelled Open after publication was not unknown", out, err)
	}
	var cancelled *authority.Failure
	if !errors.As(err, &cancelled) || !hasCode(err, "WORKSPACE_REQUEST_CANCELLED") || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("publication code or cancellation cause missing", err)
	}
	if journal.publications != 1 || journal.withdrawals != 0 || endpoint.methods == nil || s.slotNow() == nil || !s.slotNow().StartupUncertain() {
		t.Fatal("cancelled Open replayed, withdrew or lost its uncertainty", journal.publications, journal.withdrawals)
	}

	// Contrast: a request cancelled before any publication is not marked as a
	// possibly published one. Its refusal is the unchanged workspace failure, not
	// the publication code, and nothing was published.
	before, journal, _, _, in := newConnectorFixture(t)
	early, stop := context.WithCancel(context.Background())
	stop()
	out, err = before.Methods()["computer.connector.open"].Handle(early, desktop.Request{RequestID: "request", OperationID: "early-open", Body: body})
	if out != nil || err == nil || hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") || !strings.Contains(err.Error(), "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") {
		t.Fatal("cancellation before publication changed its refusal", out, err)
	}
	if journal.publications != 0 || before.slotNow() != nil {
		t.Fatal("early cancellation published", journal.publications)
	}

	// An endpoint that fails to start after publication keeps its own cause.
	failed, journal, _, _, in := newConnectorFixture(t)
	sentinel := errors.New("endpoint start sentinel")
	failed.start = func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (connectorEndpoint, error) {
		return nil, sentinel
	}
	if body, err = json.Marshal(in); err != nil {
		t.Fatal(err)
	}
	out, err = failed.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "start-open", Body: body})
	if out != nil || failure.Of(err) != failure.Unknown || !errors.Is(err, sentinel) || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("endpoint start failure after publication lost its cause or certainty", out, err)
	}
	if journal.publications != 1 {
		t.Fatal("endpoint start failure replayed the publication", journal.publications)
	}
}

// A start that fails after building part of its transport must still hand that
// transport to the slot, so Shutdown closes it exactly once. Open stays unknown,
// keeps the start cause, and nothing is published or withdrawn twice. Moving the
// transport attachment after the error check leaks the partial transport.
func TestComputerConnectorPartialStartFailureClosesItsTransportOnce(t *testing.T) {
	s, journal, _, endpoint, in := newConnectorFixture(t)
	sentinel := errors.New("partial endpoint start sentinel")
	start := s.start
	s.start = func(ctx context.Context, b wire.ComputerConnectorBinding, m map[string]desktop.Method) (connectorEndpoint, error) {
		built, err := start(ctx, b, m)
		if err != nil {
			t.Fatal("fixture start failed", err)
		}
		return built, sentinel
	}
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["computer.connector.open"].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: "partial-open", Body: body})
	if out != nil || failure.Of(err) != failure.Unknown || !errors.Is(err, sentinel) || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("partial start failure gave an endpoint or lost its cause or uncertainty", out, err)
	}
	first, second := s.Shutdown(), s.Shutdown()
	if first == nil || second == nil {
		t.Fatal("shutdown of an uncertain slot reported success", first, second)
	}
	if endpoint.closes != 1 || journal.publications != 1 || journal.withdrawals != 1 {
		t.Fatal("partial transport closed, published or withdrawn the wrong number of times", endpoint.closes, journal.publications, journal.withdrawals)
	}
}

func hasCode(err error, code string) bool {
	if f, ok := err.(*authority.Failure); ok && f.Code == code {
		return true
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		for _, cause := range wrapped.Unwrap() {
			if hasCode(cause, code) {
				return true
			}
		}
	case interface{ Unwrap() error }:
		return hasCode(wrapped.Unwrap(), code)
	}
	return false
}

type connectorRefusedReadFixture struct {
	*settingsNativeFixture
	reads int
}

func (n *connectorRefusedReadFixture) Read(ctx context.Context, in port.ReadRequest) (*port.ReadResponse, error) {
	n.reads++
	return n.settingsNativeFixture.Read(ctx, in)
}

func TestComputerConnectorWithdrawnReadKeepsWireRefusal(t *testing.T) {
	s, access, native, endpoint, in := newConnectorFixture(t)
	spy := &connectorRefusedReadFixture{settingsNativeFixture: native}
	s.root.native = spy
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.PutApproval(access.approval)
	s.root.publication.approval = access.approval.Clone()
	out, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.root.Deactivate(context.Background(), "withdraw"); err != nil {
		t.Fatal(err)
	}
	e := out.Execution
	request := wire.ComputerReadRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "withdrawn-read", WorkspaceId: "work", RelativePath: "note.md"}
	result := computerInvoke(t, endpoint.methods["computer.workspace.read"], request)
	if result.Status != "refused" || wire.Validate("ComputerReadRefusal", result.Data) != nil {
		t.Fatal("withdrawal lost its known wire refusal", result)
	}
	var refusal wire.ComputerReadRefusal
	if err := json.Unmarshal(result.Data, &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || refusal.Source != "authority-store" || refusal.Retry != "never" || refusal.Request == nil || *refusal.Request != request || native.calls != 0 || spy.reads != 0 {
		t.Fatal("withdrawal changed classification, identity or reached native IO", refusal)
	}
}

// connectorOpenProbe records, in order, the observable effects one Open
// performs through the fixture seams: owner approval reads, the participant
// publication, the endpoint start, the launch publication and transport
// closes. Hooks let a case inject a failure at one exact step.
type connectorOpenProbe struct {
	log        []string
	onApproval func()
	// beforeStart runs inside the endpoint start, before the fixture starts.
	beforeStart func()
	// wrapStart replaces what the fixture start returned.
	wrapStart func(connectorEndpoint, error) (connectorEndpoint, error)
	// launch replaces the launch publication result; afterLaunch runs once
	// the launch was handed to the endpoint.
	launch      func(file, digest string, err error) (string, string, error)
	afterLaunch func()
}

func probeConnectorOpen(s *computerConnector, j *connectorJournalFixture) *connectorOpenProbe {
	p := &connectorOpenProbe{}
	j.after = func() {
		p.log = append(p.log, "approval")
		if p.onApproval != nil {
			p.onApproval()
		}
	}
	j.onPublish = func(port.ConnectorLaunch) { p.log = append(p.log, connectorPublicationStep(s, "publish")) }
	start := s.start
	s.start = func(ctx context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		p.log = append(p.log, "start")
		if p.beforeStart != nil {
			p.beforeStart()
		}
		transport, err := start(ctx, b, methods)
		if transport != nil {
			transport = connectorProbedTransport{ConnectorTransport: transport, probe: p}
		}
		if p.wrapStart != nil {
			return p.wrapStart(transport, err)
		}
		return transport, err
	}
	return p
}

// connectorPublicationStep names a participant publication or resume step,
// marking one that runs before its slot is installed with uncertain startup.
func connectorPublicationStep(s *computerConnector, step string) string {
	if slot := s.slotNow(); slot == nil || !slot.StartupUncertain() {
		return step + " before its slot"
	}
	return step
}

// take returns the effects recorded so far and starts a new record.
func (p *connectorOpenProbe) take() []string {
	log := p.log
	p.log = nil
	return log
}

type connectorProbedTransport struct {
	port.ConnectorTransport
	probe    *connectorOpenProbe
	endpoint *connectordomain.Endpoint // replaces the started endpoint when set
}

func (t connectorProbedTransport) Endpoint() connectordomain.Endpoint {
	if t.endpoint != nil {
		return *t.endpoint
	}
	return t.ConnectorTransport.Endpoint()
}

func (t connectorProbedTransport) PublishLaunch(ctx context.Context, data []byte) (string, string, error) {
	t.probe.log = append(t.probe.log, "launch")
	file, digest, err := t.ConnectorTransport.PublishLaunch(ctx, data)
	if t.probe.launch != nil {
		file, digest, err = t.probe.launch(file, digest, err)
	}
	if t.probe.afterLaunch != nil {
		t.probe.afterLaunch()
	}
	return file, digest, err
}

func (t connectorProbedTransport) Close(ctx context.Context) error {
	t.probe.log = append(t.probe.log, "transport-close")
	return t.ConnectorTransport.Close(ctx)
}

// connectorGuardClosed reports whether the slot's host guard refuses every
// later currentness check.
func connectorGuardClosed(slot *connectorSlot) bool {
	g := slot.Attachment().guard
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closed
}

// connectorPendLedger leaves one pending operation in the recovery ledger, so
// the next recovery checkpoint finds it unsettled.
func connectorPendLedger(s *computerConnector) {
	s.mutations.fixture().Gate().Lock()
	s.mutations.fixture().Records()["raced-pending"] = &settingsMutationOperation{pending: true}
	s.mutations.fixture().Gate().Unlock()
}

func connectorRecoveryReserved(s *computerConnector) bool {
	s.mutations.fixture().Gate().Lock()
	defer s.mutations.fixture().Gate().Unlock()
	return s.mutations.fixture().State().Reserved
}

func connectorStoreUnavailable(err error) bool {
	var store *workspacect.Failure
	return errors.As(err, &store) && store.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
}

// Every step of Open after the first possible participant publication fails
// as unknown, keeps its cause, closes the slot's guard and leaves the slot
// installed with its startup uncertain. Nothing is republished: a second Open
// is refused before it claims anything, and Shutdown settles the slot once,
// closing exactly the transport the start returned. The probe log pins the
// exact effect order of the failed Open.
func TestComputerConnectorEveryFailureAfterPublicationIsUnknownAndNeverRepublished(t *testing.T) {
	sentinel := errors.New("after publication sentinel")
	approvals := []string{"approval", "approval"}                        // approval refresh, current approval
	recovery := []string{"approval", "approval", "approval", "approval"} // ... plus reservation, first checkpoint
	with := func(prefix []string, steps ...string) []string { return append(slices.Clone(prefix), steps...) }
	isSentinel := func(err error) bool { return errors.Is(err, sentinel) }
	for _, test := range []struct {
		name                string
		recovery, lifecycle bool
		inject              func(s *computerConnector, j *connectorJournalFixture, p *connectorOpenProbe, cancel context.CancelFunc)
		log                 []string
		transport           bool
		cause               func(error) bool
	}{
		{name: "participant publication reply lost", inject: func(_ *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ context.CancelFunc) {
			j.lost = true
		}, log: with(approvals, "publish"), cause: func(err error) bool { return strings.Contains(err.Error(), "lost publication response") }},
		{name: "route", inject: func(s *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ context.CancelFunc) {
			j.afterAdmit = func() { s.root.native = nil }
		}, log: with(approvals, "publish"), cause: connectorStoreUnavailable},
		{name: "endpoint start error", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.wrapStart = func(connectorEndpoint, error) (connectorEndpoint, error) { return nil, sentinel }
		}, log: with(approvals, "publish", "start"), cause: isSentinel},
		{name: "endpoint start without transport", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.wrapStart = func(connectorEndpoint, error) (connectorEndpoint, error) { return nil, nil }
		}, log: with(approvals, "publish", "start"), cause: connectorStoreUnavailable},
		{name: "partial endpoint start", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.wrapStart = func(transport connectorEndpoint, _ error) (connectorEndpoint, error) { return transport, sentinel }
		}, log: with(approvals, "publish", "start"), transport: true, cause: isSentinel},
		{name: "endpoint binding mismatch", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.wrapStart = func(transport connectorEndpoint, err error) (connectorEndpoint, error) {
				endpoint := transport.Endpoint()
				endpoint.Binding.RuntimeID = "other-runtime"
				probed := transport.(connectorProbedTransport)
				probed.endpoint = &endpoint
				return probed, err
			}
		}, log: with(approvals, "publish", "start"), transport: true, cause: connectorStoreUnavailable},
		{name: "invalid endpoint", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.wrapStart = func(transport connectorEndpoint, err error) (connectorEndpoint, error) {
				endpoint := transport.Endpoint()
				endpoint.Token = ""
				probed := transport.(connectorProbedTransport)
				probed.endpoint = &endpoint
				return probed, err
			}
		}, log: with(approvals, "publish", "start"), transport: true, cause: connectorStoreUnavailable},
		{name: "launch publication", lifecycle: true, inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.launch = func(file, digest string, _ error) (string, string, error) { return file, digest, sentinel }
		}, log: with(approvals, "publish", "start", "launch"), transport: true, cause: isSentinel},
		{name: "invalid launch receipt", lifecycle: true, inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.launch = func(file, _ string, err error) (string, string, error) { return file, "not-a-digest", err }
		}, log: with(approvals, "publish", "start", "launch"), transport: true, cause: connectorStoreUnavailable},
		{name: "reconnect after withdrawal", inject: func(s *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.beforeStart = func() { _, _ = s.root.guard.deactivate() }
		}, log: with(approvals, "publish", "start"), transport: true, cause: func(err error) bool { return hasCode(err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE") }},
		{name: "reconnect after cancellation", inject: func(_ *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, cancel context.CancelFunc) {
			p.beforeStart = cancel
		}, log: with(approvals, "publish", "start"), transport: true, cause: func(err error) bool { return hasCode(err, "WORKSPACE_REQUEST_CANCELLED") }},
		{name: "recovery check after publication", recovery: true, inject: func(s *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ context.CancelFunc) {
			j.afterAdmit = func() { connectorPendLedger(s) }
		}, log: with(recovery, "publish", "approval"), cause: connectorStoreUnavailable},
		{name: "recovery check before launch", recovery: true, lifecycle: true, inject: func(s *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.beforeStart = func() { connectorPendLedger(s) }
		}, log: with(recovery, "publish", "approval", "start", "approval"), transport: true, cause: connectorStoreUnavailable},
		{name: "recovery check after reconnect", recovery: true, inject: func(s *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.beforeStart = func() { connectorPendLedger(s) }
		}, log: with(recovery, "publish", "approval", "start", "approval"), transport: true, cause: connectorStoreUnavailable},
		{name: "recovery check after launch", recovery: true, lifecycle: true, inject: func(s *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ context.CancelFunc) {
			p.afterLaunch = func() { connectorPendLedger(s) }
		}, log: with(recovery, "publish", "approval", "start", "approval", "launch", "approval"), transport: true, cause: connectorStoreUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			var s *computerConnector
			var j *connectorJournalFixture
			var in wire.ComputerConnectorOpen
			if test.recovery {
				s, j, _, _, in = connectorMutationFixture(t)
				in, _ = closeRecoveryFixture(t, s, in)
			} else {
				s, j, _, _, in = newConnectorFixture(t)
			}
			if test.lifecycle {
				challenge, root := strings.Repeat("c", 64), "/private/tmp/lifecycle"
				in.ChallengeSha256, in.LifecycleRoot = &challenge, &root
			}
			publications, withdrawals, attempts := j.publications, j.withdrawals, s.sessionFixture().RecentOpens()
			p := probeConnectorOpen(s, j)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			test.inject(s, j, p, cancel)
			out, err := s.Open(ctx, "failed-open", in)
			if out != nil || err == nil || failure.Of(err) != failure.Unknown || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") || !test.cause(err) {
				t.Fatal("failure after publication was not unknown with its cause", out, err)
			}
			if log := p.take(); !slices.Equal(log, test.log) {
				t.Fatalf("effects %v, want %v", log, test.log)
			}
			if !s.root.effects.TryLock() {
				t.Fatal("failed Open kept the root publication lock")
			}
			s.root.effects.Unlock()
			slot := s.slotNow()
			if slot == nil || !slot.StartupUncertain() || !connectorGuardClosed(slot) || (slot.Transport() != nil) != test.transport {
				t.Fatal("failed Open did not keep its uncertain slot behind a closed guard with its transport")
			}
			if j.publications != publications+1 || j.withdrawals != withdrawals || s.sessionFixture().RecentOpens() != attempts+1 || s.root.claims().State("failed-open") == fence.Absent {
				t.Fatal("failed Open published, withdrew or consumed the wrong amount", j.publications-publications, j.withdrawals-withdrawals, s.sessionFixture().RecentOpens()-attempts)
			}
			if test.recovery && (connectorRecoveryReserved(s) || !s.sessionFixture().Closed().Consumed) {
				t.Fatal("failed recovery Open leaked its reservation or restored its origin")
			}
			if again, err := s.Open(context.Background(), "after-failed-open", in); again != nil || err == nil || j.publications != publications+1 ||
				s.sessionFixture().RecentOpens() != attempts+1 || s.root.claims().State("after-failed-open") != fence.Absent || len(p.take()) != 0 {
				t.Fatal("an Open after the unknown one republished or consumed anything", again, err)
			}
			first, second := s.Shutdown(), s.Shutdown()
			closes := []string(nil)
			if test.transport {
				closes = []string{"transport-close"}
			}
			if first == nil || second == nil || !slices.Equal(p.take(), closes) || j.withdrawals != withdrawals+1 || j.publications != publications+1 {
				t.Fatal("shutdown of the unknown Open did not settle it exactly once", first, second, j.withdrawals-withdrawals)
			}
		})
	}
}

// Every refusal before the first possible participant publication publishes
// nothing and installs no slot. The pins are where the operation ID is
// claimed and the attempt window consumed: the top guard conditions consume
// neither, a refused claim consumes nothing, and every refusal after the claim
// has consumed both. The probe log pins the owner approval reads made.
func TestComputerConnectorRefusalsBeforePublicationPublishNothing(t *testing.T) {
	type outcome struct {
		claimed, attempted bool
		log                []string
		class              string
	}
	const storeUnavailable = "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	top := outcome{class: storeUnavailable}
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, s *computerConnector, j *connectorJournalFixture, p *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context
		want  outcome
	}{
		{"nil context", func(*testing.T, *computerConnector, *connectorJournalFixture, *connectorOpenProbe, *wire.ComputerConnectorOpen) context.Context {
			return nil
		}, top},
		{"ended context", func(*testing.T, *computerConnector, *connectorJournalFixture, *connectorOpenProbe, *wire.ComputerConnectorOpen) context.Context {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx
		}, top},
		{"ended lifetime", func(_ *testing.T, s *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			s.cancel()
			return context.Background()
		}, top},
		{"invalid request", func(_ *testing.T, _ *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			in.RuntimeId = ""
			return context.Background()
		}, top},
		{"foreign ledger", func(t *testing.T, s *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			foreign, _, _, _ := settingsFixture(t)
			deps, _, _ := chatMutationDependencies()
			var err error
			if s.mutations, err = settingsMutationIngress(foreign, deps); err != nil {
				t.Fatal(err)
			}
			return context.Background()
		}, top},
		{"lifecycle root without challenge", func(_ *testing.T, _ *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			root := "/private/tmp/lifecycle"
			in.LifecycleRoot = &root
			return context.Background()
		}, top},
		{"relative lifecycle root", func(_ *testing.T, _ *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			challenge, root := strings.Repeat("c", 64), "private/tmp/lifecycle"
			in.ChallengeSha256, in.LifecycleRoot = &challenge, &root
			return context.Background()
		}, top},
		{"claimed operation", func(t *testing.T, s *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			if err := s.root.claim("refused-open"); err != nil {
				t.Fatal(err)
			}
			return context.Background()
		}, outcome{claimed: true, class: storeUnavailable}},
		{"unknown root", func(_ *testing.T, s *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			s.root.unknown = true
			return context.Background()
		}, top},
		{"foreign publication", func(_ *testing.T, _ *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			in.Publication.ApprovalDigest = strings.Repeat("c", 64)
			return context.Background()
		}, outcome{claimed: true, attempted: true, class: storeUnavailable}},
		{"approval refresh", func(_ *testing.T, _ *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			j.approval.ExpiresAt = j.approval.ExpiresAt.Add(time.Second)
			return context.Background()
		}, outcome{claimed: true, attempted: true, log: []string{"approval"}, class: storeUnavailable}},
		{"settings authority after refresh", func(_ *testing.T, s *computerConnector, _ *connectorJournalFixture, p *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			p.onApproval = func() {
				p.onApproval = nil
				s.root.mu.Lock()
				s.root.unknown = true
				s.root.mu.Unlock()
			}
			return context.Background()
		}, outcome{claimed: true, attempted: true, log: []string{"approval"}, class: storeUnavailable}},
		{"current approval", func(_ *testing.T, _ *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			j.revision = 3 // older than the Settings publication's Store revision
			return context.Background()
		}, outcome{claimed: true, attempted: true, log: []string{"approval", "approval"}, class: storeUnavailable}},
		{"zero connector generation", func(_ *testing.T, _ *computerConnector, _ *connectorJournalFixture, _ *connectorOpenProbe, in *wire.ComputerConnectorOpen) context.Context {
			in.ConnectorGeneration = "0"
			return context.Background()
		}, outcome{claimed: true, attempted: true, log: []string{"approval", "approval"}, class: storeUnavailable}},
		{"owner constructor", func(_ *testing.T, _ *computerConnector, j *connectorJournalFixture, _ *connectorOpenProbe, _ *wire.ComputerConnectorOpen) context.Context {
			j.clock.now = j.approval.ExpiresAt.Add(time.Second)
			return context.Background()
		}, outcome{claimed: true, attempted: true, log: []string{"approval", "approval"}, class: "AUTHORITY_EXPIRED"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, j, _, _, in := newConnectorFixture(t)
			p := probeConnectorOpen(s, j)
			ctx := test.setup(t, s, j, p, &in)
			out, err := s.Open(ctx, "refused-open", in)
			class := "none"
			var store *workspacect.Failure
			var coded *authority.Failure
			switch {
			case err == nil:
			case hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN"):
				class = "unknown after publication"
			case errors.As(err, &store):
				class = store.Code
			case errors.As(err, &coded):
				class = coded.Code
			}
			if out != nil || class != test.want.class {
				t.Fatalf("refusal %q (%v), want %q", class, err, test.want.class)
			}
			if log := p.take(); !slices.Equal(log, test.want.log) {
				t.Fatalf("effects %v, want %v", log, test.want.log)
			}
			claimed := s.root.claims().State("refused-open") != fence.Absent
			if j.publications != 0 || j.withdrawals != 0 || s.slotNow() != nil || claimed != test.want.claimed || (s.sessionFixture().RecentOpens() == 1) != test.want.attempted {
				t.Fatal("refusal before publication had an effect", j.publications, j.withdrawals, claimed, s.sessionFixture().RecentOpens())
			}
			if !s.root.effects.TryLock() {
				t.Fatal("refused Open kept the root publication lock")
			}
			s.root.effects.Unlock()
			if err := s.Shutdown(); err != nil || j.withdrawals != 0 {
				t.Fatal("a refused Open left something to settle", err)
			}
		})
	}
}
