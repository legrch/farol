package boot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Real root/connector policy with injected stores, endpoint and native ports.
// These cases do not start an app, backend process, socket or provider.
func TestComputerConnectorReadOnlyProfileWithMutationOwner(t *testing.T) {
	s, access, reads, _, in := newConnectorFixture(t)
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
	if result := connectorListFixture(t, s, out); result.Status != "ok" || reads.calls != 1 || access.publications != 1 {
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
	if journal.publications != 0 || endpoint.methods != nil || s.slotNow() != nil || s.root.used.State(request.OperationID) == fence.Absent {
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
