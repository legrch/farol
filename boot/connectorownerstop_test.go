package boot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	check "github.com/legrch/farol/modules/computer/domain/connector"
	journal "github.com/legrch/farol/modules/computer/domain/journal"
	"github.com/legrch/farol/transport/desktop"
)

// Real owner/boot composition with injected endpoint, clock and journals only.
// These fixtures do not prove native endpoint closure or physical UI behavior.
func stopOwnerFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, wire.ComputerConnectorOpen, wire.ComputerConnectorHealthRequest) {
	t.Helper()
	s, j, _, _, in := connectorMutationFixture(t)
	reason := "owner_stop"
	binding := s.current.opened.Endpoint.Binding
	closed, err := s.Close(context.Background(), "owner-stop", wire.ComputerConnectorClose{Binding: binding, Reason: &reason})
	if err != nil || closed == nil || closed.Recovery == nil || *closed.Recovery != "settled" {
		t.Fatal("fixture did not close original", closed, err)
	}
	return s, j, in, wire.ComputerConnectorHealthRequest{Binding: binding, ExpectedInstanceId: binding.RuntimeId}
}

func TestOwnerStoppedHealthUsesOriginalRetiredOwnerWithoutEffects(t *testing.T) {
	s, j, _, query := stopOwnerFixture(t)
	origin := s.closed
	attempts, revision, withdrawals := len(s.recentOpens), j.revision, j.withdrawals
	expiry := j.approval.ExpiresAt
	got := healthRead(t, s, query)
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady || got.ObservedAtMillis == nil || got.ValidUntilMillis == nil || got.LastPollSuccessMillis != nil || got.LastResponseAcceptedMillis != nil || got.NextRetryMillis != nil {
		t.Fatal("invalid stopped result", got)
	}
	j.clock.now = j.clock.now.Add(time.Second)
	next := healthRead(t, s, query)
	if *next.ObservedAtMillis == *got.ObservedAtMillis || s.current != nil || s.closed != origin || origin.consumed || len(s.recentOpens) != attempts || j.revision != revision || j.withdrawals != withdrawals || !j.approval.ExpiresAt.Equal(expiry) || s.mutations.recoveryReserved {
		t.Fatal("negative read altered lifecycle or authority")
	}
	if _, err := origin.retiredOwner.Reconnect(context.Background()); err == nil {
		t.Fatal("negative read reactivated old authority")
	}
}

func TestOwnerStoppedHealthRefusesMissingCrossedOrObsoleteOrigin(t *testing.T) {
	for _, mode := range []string{"binding", "instance", "snapshot", "consumed", "cause", "owner", "settings", "expired", "backend-dead", "pending-operation", "unknown-operation", "missing-ledger", "cancelled", "new-open-refused", "new-open-success"} {
		t.Run(mode, func(t *testing.T) {
			s, j, in, query := stopOwnerFixture(t)
			ctx := context.Background()
			switch mode {
			case "binding":
				query.Binding.BackendGeneration = "foreign"
			case "instance":
				query.ExpectedInstanceId = "foreign"
			case "snapshot":
				query.Snapshot = healthWireQuery(uint64(s.clock.Now().UnixMilli()), query.Binding).Snapshot
			case "consumed":
				s.closed.consumed = true
			case "cause":
				s.closed.ownerStopped = false
			case "owner":
				s.closed.owner = "foreign"
			case "settings":
				_, _ = s.root.guard.deactivate()
			case "expired":
				j.clock.now = j.clock.now.Add(24 * time.Hour)
			case "backend-dead":
				s.cancel()
			case "pending-operation":
				s.mutations.operations["pending"] = &settingsMutationOperation{pending: true}
			case "unknown-operation":
				s.mutations.operations["unknown"] = &settingsMutationOperation{}
			case "missing-ledger":
				s.mutations = nil
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "new-open-refused":
				in.RuntimeId = "replacement"
				in.Publication.Fence = "999"
				if _, err := s.Open(ctx, "replacement-refused", in); err == nil {
					t.Fatal("fixture open unexpectedly passed")
				}
			case "new-open-success":
				in.RuntimeId = "replacement"
				if _, err := s.Open(ctx, "replacement", in); err != nil {
					t.Fatal(err)
				}
				defer s.Shutdown()
			}
			out, err := healthCall(t, s, ctx, query, "")
			healthRefused(t, out, err)
		})
	}
}

func TestGenericOrFailedCloseCannotProduceOwnerStoppedHealth(t *testing.T) {
	for _, mode := range []string{"generic", "endpoint-failure", "startup-unknown"} {
		t.Run(mode, func(t *testing.T) {
			s, _, _, _, _ := connectorMutationFixture(t)
			binding := s.current.opened.Endpoint.Binding
			reason := "owner_stop"
			request := wire.ComputerConnectorClose{Binding: binding, Reason: &reason}
			switch mode {
			case "generic":
				request.Reason = nil
			case "endpoint-failure":
				s.current.endpoint.(*connectorEndpointFixture).fail = true
			case "startup-unknown":
				s.current.startupUncertain = true
			}
			_, err := s.Close(context.Background(), "close", request)
			if (err != nil) != (mode != "generic") {
				t.Fatal("unexpected Close result", err)
			}
			out, readErr := healthCall(t, s, context.Background(), wire.ComputerConnectorHealthRequest{Binding: binding, ExpectedInstanceId: binding.RuntimeId}, "")
			healthRefused(t, out, readErr)
		})
	}
}

// Forces the actual renewal-currentness path into the close/withdraw interval.
// Deterministic injected endpoint ordering, not a native scheduling witness.
func TestOwnerStopRenewalReadAfterGuardClosureKeepsKnownAcknowledgement(t *testing.T) {
	s, j, _, _, _ := connectorMutationFixture(t)
	slot := s.current
	if slot.renewalScope == nil {
		t.Fatal("fixture lacks original renewal scope")
	}
	checked := false
	slot.endpoint = recoveryClosingEndpoint{connectorEndpoint: slot.endpoint, after: func() {
		called := false
		err := s.root.withRenewalCurrent(context.Background(), slot.renewalScope, func() error { called = true; return nil })
		if err == nil || called {
			t.Fatal("closed guard allowed renewal currentness")
		}
		checked = true
	}}
	reason := "owner_stop"
	closed, err := s.Close(context.Background(), "owner-stop-after-renewal", wire.ComputerConnectorClose{Binding: slot.opened.Endpoint.Binding, Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("known successful closure lost to renewal: %+v %v", closed, err)
	}
	if !checked || s.current != nil || j.withdrawals != 1 || j.publications != 1 {
		t.Fatal("close did not retain original acknowledgement")
	}
	got := healthRead(t, s, wire.ComputerConnectorHealthRequest{Binding: closed.Binding, ExpectedInstanceId: closed.Binding.RuntimeId})
	if got.State != "stopped" || got.Reason != "owner_stopped" || got.LocalReady {
		t.Fatal("original confirmed stop was not observable", got)
	}
	if _, err := slot.owner.Reconnect(context.Background()); err == nil {
		t.Fatal("negative stop revived old admission")
	}
}

type ownerStopCancelWithdrawJournal struct {
	*connectorJournalFixture
	cancel context.CancelFunc
}

func (j ownerStopCancelWithdrawJournal) WithdrawConnector(ctx context.Context, id string) error {
	err := j.connectorJournalFixture.WithdrawConnector(ctx, id)
	if err == nil {
		j.cancel()
	}
	return err
}

func TestOwnerStopPresentationRefusalCannotEraseAcknowledgedClose(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	callCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.journal = ownerStopCancelWithdrawJournal{connectorJournalFixture: j, cancel: cancel}
	opened, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	reason := "owner_stop"
	closed, err := s.Close(callCtx, "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding, Reason: &reason})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatalf("presentation refusal erased known close: %+v %v", closed, err)
	}
	if s.current != nil || endpoint.closes != 1 || j.withdrawals != 1 || j.publications != 1 || s.closed == nil || s.closed.ownerStopped {
		t.Fatal("presentation refusal changed closure or invented stopped proof")
	}
	out, err := healthCall(t, s, context.Background(), wire.ComputerConnectorHealthRequest{Binding: closed.Binding, ExpectedInstanceId: closed.Binding.RuntimeId}, "")
	healthRefused(t, out, err)
	if _, err := s.Close(context.Background(), "replay", wire.ComputerConnectorClose{Binding: closed.Binding, Reason: &reason}); err == nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("known close was replayed")
	}
}

// Characterization of the eight trusted host-pipe methods computer.stop.* and
// computer.check.*: every request is sent through the registered handler of a
// real ComputerIngress over the real Stop and connection-check owners, with
// only their stores and native ports scripted. Expected bytes were taken from
// the behavior before the methods left boot and must not change.
const (
	pipeOp             = "11111111-1111-4111-8111-111111111111"
	pipeStopEffect     = "22222222-2222-4222-8222-222222222222"
	pipeSettingsEffect = "33333333-3333-4333-8333-333333333333"
	pipeCleanupEffect  = "44444444-4444-4444-8444-444444444444"
	pipeBoot           = "55555555-5555-4555-8555-555555555555"
	pipeParent         = "66666666-6666-4666-8666-666666666666"
)

func pipeDigest(c string) string { return strings.Repeat(c, 64) }

// hostPipeCase scripts one request. err is the failure the owner reports to the
// handler; the owner-specific scripting that produces it lives in the fakes.
type hostPipeCase struct {
	name        string
	method      string
	operationID string
	body        string
	noOwner     bool
	err         error
	notFirst    bool
	ledger      journal.StopLedger
	entry       check.Entry
	observed    *check.Entry
	prompt      string
	available   bool
	want        hostPipeWant
}

// hostPipeWant is the exact handler result: an outcome with its data bytes, an
// unchanged owner failure (passErr), or the store-unavailable failure.
type hostPipeWant struct {
	status, code, data string
	passErr            bool
	unavailable        bool
}

const (
	pipeInvalid         = "invalid_ingress_request"
	pipeStopRefused     = "computer_stop_refused"
	pipeStopPending     = "computer_stop_pending"
	pipeStopCapacity    = "computer_stop_capacity"
	pipeCheckRefused    = "computer_connection_check_refused"
	pipeCheckUnknown    = "computer_connection_check_unknown"
	pipeCheckUnrecorded = "computer_connection_check_send_unrecorded"
)

type pipeStopStore struct {
	c        *hostPipeCase
	began    journal.StopRequest
	advanced []journal.StopEntry
	refused  []string
}

func (s *pipeStopStore) BeginStop(_ context.Context, r journal.StopRequest) (journal.StopEntry, bool, error) {
	s.began = r
	return journal.StopEntry{Request: r, Phase: journal.StopAdmissionIntent}, !s.c.notFirst, s.c.err
}
func (s *pipeStopStore) AdvanceStop(_ context.Context, _ string, next journal.StopEntry) error {
	s.advanced = append(s.advanced, next)
	return nil
}
func (s *pipeStopStore) ObserveOriginalStop(_ context.Context, id string) (journal.StopEntry, error) {
	return journal.StopEntry{Request: journal.StopRequest{OperationID: id}, Phase: journal.StopEffectIntent}, s.c.err
}
func (s *pipeStopStore) ObserveStopLedger(context.Context) (journal.StopLedger, error) {
	return s.c.ledger, s.c.err
}
func (s *pipeStopStore) RefuseStopBeforeDispatch(_ context.Context, id string) error {
	s.refused = append(s.refused, id)
	return s.c.err
}

type pipeStopBoot struct{}

func (pipeStopBoot) Current(context.Context) (string, error) { return pipeBoot, nil }

type pipeStopConnector struct{ verified [][5]string }

func (*pipeStopConnector) CurrentStopBinding(context.Context) (connectorsvc.StopConnectorBinding, error) {
	return connectorsvc.StopConnectorBinding{BuildID: pipeDigest("c"), BackendGeneration: "backend-1", RuntimeID: "runtime-1", ConnectorGeneration: "1"}, nil
}
func (c *pipeStopConnector) VerifyOriginalClose(_ context.Context, a, b, d, e, f string) error {
	c.verified = append(c.verified, [5]string{a, b, d, e, f})
	return nil
}

type pipeCheckStore struct {
	c        *hostPipeCase
	claimed  check.Request
	prepared check.Scope
	phases   []check.Phase
	receipts []*check.Receipt
}

func (s *pipeCheckStore) ClaimConnectionCheck(_ context.Context, r check.Request) (check.Entry, bool, error) {
	s.claimed = r
	return s.c.entry, !s.c.notFirst, s.c.err
}
func (s *pipeCheckStore) PrepareConnectionCheck(_ context.Context, _ string, scope check.Scope) (check.Entry, string, error) {
	s.prepared = scope
	return s.c.entry, s.c.prompt, s.c.err
}
func (s *pipeCheckStore) AdvanceConnectionCheck(_ context.Context, _ string, phase check.Phase, receipt *check.Receipt) (check.Entry, bool, error) {
	s.phases = append(s.phases, phase)
	s.receipts = append(s.receipts, receipt)
	return s.c.entry, true, s.c.err
}
func (s *pipeCheckStore) CheckStatus(context.Context, string) (check.Entry, bool, error) {
	switch {
	case s.c.method == "computer.check.observe":
		return s.c.entry, true, s.c.err
	case s.c.observed != nil:
		return *s.c.observed, true, nil
	case s.c.method == "computer.check.prepare":
		return check.Entry{Request: check.Request{OperationID: pipeOp}, Phase: check.Claimed}, true, nil
	}
	return s.c.entry, true, nil
}
func (*pipeCheckStore) CheckPending(context.Context) (bool, error) { return false, nil }

type pipeCheckNative struct{ c *hostPipeCase }

func (n pipeCheckNative) CurrentConnectionCheck(context.Context) (connectorsvc.ConnectionCheckBinding, error) {
	return connectorsvc.ConnectionCheckBinding{
		BuildID: pipeDigest("c"), BackendGeneration: "backend-1", RuntimeID: "runtime-1", ConnectorGeneration: "1",
		ComputerGeneration: "7", ChallengeDigest: pipeDigest("d"), ProofDigest: pipeDigest("f"),
		ProofWorkspaceID: "ws-1", ProofCurrent: true,
	}, nil
}
func (pipeCheckNative) ArmOriginalStatusCheck(context.Context, string, string, check.Scope) error {
	return nil
}
func (pipeCheckNative) RecordOriginalStatusSend(context.Context, string, check.Scope) error {
	return nil
}
func (n pipeCheckNative) ConfirmOriginalConnectionCheck(context.Context, string, check.Scope) (string, error) {
	if n.c.available || n.c.method == "computer.check.advance" {
		return "native-digest", nil
	}
	return "", nil
}
func (pipeCheckNative) RetireOriginalConnectionCheck(context.Context, string, check.Scope) error {
	return nil
}

type hostPipeFixture struct {
	ingress   *ComputerIngress
	stop      *pipeStopStore
	stopLink  *pipeStopConnector
	checkSide *pipeCheckStore
}

func newHostPipe(c *hostPipeCase) hostPipeFixture {
	f := hostPipeFixture{ingress: &ComputerIngress{}}
	if c.noOwner {
		return f
	}
	f.stop, f.stopLink, f.checkSide = &pipeStopStore{c: c}, &pipeStopConnector{}, &pipeCheckStore{c: c}
	f.ingress.stopOwner = connectorsvc.NewOriginalStopOwner(f.stop, pipeStopBoot{}, f.stopLink, connectorsvc.StopScope{
		ProfileID: "profile-1", OwnerID: "owner-1", ComputerID: "computer-1", BackendGeneration: "backend-1", HostLifetimeID: "host-1"})
	f.ingress.checkOwner = connectorsvc.NewConnectionCheckOwner(f.checkSide, pipeCheckNative{c: c},
		connectorsvc.ConnectionCheckScope{ProfileID: "profile-1", OwnerID: "owner-1", ComputerID: "computer-1"})
	return f
}

func runHostPipeCase(t *testing.T, c hostPipeCase) hostPipeFixture {
	t.Helper()
	f := newHostPipe(&c)
	method, ok := f.ingress.Methods()[c.method]
	if !ok {
		t.Fatalf("%s is not registered", c.method)
	}
	out, err := method.Handle(context.Background(), desktop.Request{OperationID: c.operationID, Body: []byte(c.body)})
	switch {
	case c.want.passErr:
		if out != nil || !errors.Is(err, c.err) {
			t.Fatalf("owner failure was not passed through unchanged: %#v %v", out, err)
		}
	case c.want.unavailable:
		var failure *workspacect.Failure
		if out != nil || !errors.As(err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
			t.Fatalf("expected the store-unavailable failure: %#v %v", out, err)
		}
	default:
		if err != nil || out == nil || out.Status != c.want.status || out.Code != c.want.code || string(out.Data) != c.want.data {
			t.Fatalf("wrong outcome: %#v %v", out, err)
		}
	}
	return f
}

// pipeInvalidCases are the ingress refusals every method shares: the wrong
// operation identity with a valid body, and bodies that are empty, truncated,
// not an object, carry a duplicate key or a field outside the closed shape.
// Each runs with and without an owner, so a refusal that survives a missing
// owner proves validation runs first.
func pipeInvalidCases(method string, requiresIdentity bool, validBody string, schemaInvalid ...string) []hostPipeCase {
	identity, wrongIdentity := "", pipeOp
	if requiresIdentity {
		identity, wrongIdentity = pipeOp, ""
	}
	var cases []hostPipeCase
	for _, noOwner := range []bool{false, true} {
		suffix := map[bool]string{false: "", true: "/no-owner"}[noOwner]
		add := func(name, op, body string) {
			cases = append(cases, hostPipeCase{name: name + suffix, method: method, operationID: op, body: body, noOwner: noOwner,
				want: hostPipeWant{status: "refused", code: pipeInvalid}})
		}
		add("wrong-identity", wrongIdentity, validBody)
		add("empty-body", identity, ``)
		add("truncated-json", identity, `{`)
		add("null-body", identity, `null`)
		add("array-body", identity, `[]`)
		add("unknown-field", identity, `{"unexpected":true}`)
		add("duplicate-key", identity, `{"unexpected":1,"unexpected":2}`)
		for i, body := range schemaInvalid {
			add("schema-invalid-"+string(rune('a'+i)), identity, body)
		}
	}
	return cases
}

func pipeStopAdmitBody(op string) string {
	return `{"operationId":"` + op + `","requestDigest":"` + pipeDigest("a") + `","commandKind":"computer.update-commands","commandDigest":"` + pipeDigest("b") +
		`","purpose":"workspace-change","consentDigest":"` + pipeDigest("c") + `","expectedRevision":"3","computerGeneration":"7","connectorGeneration":"1","settingsDigest":"` + pipeDigest("d") +
		`","stopEffectId":"` + pipeStopEffect + `","settingsEffectId":"` + pipeSettingsEffect + `","cleanupEffectId":"` + pipeCleanupEffect + `"}`
}

func pipeStopAdvanceBody(parent, phase string) string {
	return `{"parentOperationId":"` + parent + `","phase":"` + phase + `"}`
}

// pipeStopFailures are the owner failures the Stop outcome maps, with the
// outcome each one reaches. An unclassified failure is passed through.
func pipeStopFailures(method, op, body string) []hostPipeCase {
	refused := func(code string) hostPipeWant { return hostPipeWant{status: "refused", code: code} }
	return []hostPipeCase{
		{name: "owner-refused", method: method, operationID: op, body: body, err: journal.ErrStopRefused, want: refused(pipeStopRefused)},
		{name: "owner-pending", method: method, operationID: op, body: body, err: journal.ErrStopPending, want: refused(pipeStopPending)},
		{name: "owner-capacity", method: method, operationID: op, body: body, err: journal.ErrStopCapacity, want: refused(pipeStopCapacity)},
		{name: "owner-pending-wrapped", method: method, operationID: op, body: body, err: errors.Join(errors.New("context"), journal.ErrStopPending), want: refused(pipeStopPending)},
		{name: "owner-unknown-passes-through", method: method, operationID: op, body: body, err: journal.ErrStopUnknown, want: hostPipeWant{passErr: true}},
		{name: "owner-unclassified-passes-through", method: method, operationID: op, body: body, err: errors.New("disk full"), want: hostPipeWant{passErr: true}},
		{name: "no-owner", method: method, operationID: op, body: body, noOwner: true, want: hostPipeWant{unavailable: true}},
	}
}

func hostPipeStopCases() []hostPipeCase {
	pending := journal.StopEntry{Request: journal.StopRequest{OperationID: "pending-op"}, Phase: journal.StopEffectIntent}
	unresolved := journal.StopEntry{Request: journal.StopRequest{OperationID: "unresolved-op"}, Phase: journal.StopUnresolved}
	complete := journal.StopEntry{Request: journal.StopRequest{OperationID: "complete-op"}, Phase: journal.StopComplete}
	refusedBefore := journal.StopEntry{Request: journal.StopRequest{OperationID: "refused-op"}, Phase: journal.StopRefusedBeforeDispatch}
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const status = "computer.stop.status"
	cases = append(cases, pipeInvalidCases(status, false, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "status/empty-ledger", method: status, body: `{}`,
			want: ok(`{"present":false,"restricted":false,"entryCount":0,"delivery":"not_recorded"}`)},
		hostPipeCase{name: "status/terminal-entries", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{complete, refusedBefore}},
			want: ok(`{"present":true,"restricted":false,"entryCount":2,"delivery":"not_recorded"}`)},
		hostPipeCase{name: "status/pending", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{complete, pending}},
			want: ok(`{"present":true,"restricted":true,"entryCount":2,"delivery":"not_recorded","pendingOperationId":"pending-op","pendingPhase":"stop_intent"}`)},
		hostPipeCase{name: "status/unresolved", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{unresolved}},
			want: ok(`{"present":true,"restricted":true,"entryCount":1,"delivery":"not_recorded","pendingOperationId":"unresolved-op","pendingPhase":"unresolved"}`)},
		hostPipeCase{name: "status/two-pending-is-unavailable", method: status, body: `{}`, ledger: journal.StopLedger{Entries: []journal.StopEntry{pending, unresolved}},
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(status, "", `{}`)...)

	const admit = "computer.stop.admit"
	cases = append(cases, pipeInvalidCases(admit, true, pipeStopAdmitBody(pipeOp),
		`{"operationId":"`+pipeOp+`"}`,
		strings.Replace(pipeStopAdmitBody(pipeOp), pipeDigest("a"), "not-a-digest", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), "computer.update-commands", "computer.stop", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), "workspace-change", "update", 1),
		strings.Replace(pipeStopAdmitBody(pipeOp), `"expectedRevision":"3"`, `"expectedRevision":3`, 1),
	)...)
	cases = append(cases,
		hostPipeCase{name: "admit/success", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeOp),
			want: ok(`{"parentOperationId":"` + pipeOp + `","phase":"stop_intent","first":true,"stopEffectId":"` + pipeStopEffect + `","runtimeId":"runtime-1","backendGeneration":"backend-1","buildId":"` + pipeDigest("c") + `"}`)},
		hostPipeCase{name: "admit/replay-is-refused", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeOp), notFirst: true,
			want: hostPipeWant{status: "refused", code: pipeStopRefused}},
		hostPipeCase{name: "admit/body-identity-differs", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeParent),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "admit/body-identity-differs/no-owner", method: admit, operationID: pipeOp, body: pipeStopAdmitBody(pipeParent), noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(admit, pipeOp, pipeStopAdmitBody(pipeOp))...)

	const advance = "computer.stop.advance"
	cases = append(cases, pipeInvalidCases(advance, true, pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
		`{"parentOperationId":"`+pipeParent+`"}`,
		pipeStopAdvanceBody(pipeParent, "stop_intent"),
		pipeStopAdvanceBody("!bad", "cleanup_intent"),
		`{"parentOperationId":"`+pipeParent+`","phase":"stop_ack","closure":{}}`,
		`{"parentOperationId":"`+pipeParent+`","phase":"cleanup_intent","settingsAck":null}`,
	)...)
	cases = append(cases,
		hostPipeCase{name: "advance/success", method: advance, operationID: pipeOp, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
			want: ok(`{"parentOperationId":"` + pipeParent + `","phase":"cleanup_intent","delivery":"not_recorded"}`)},
		hostPipeCase{name: "advance/parent-is-this-request", method: advance, operationID: pipeParent, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "advance/parent-is-this-request/no-owner", method: advance, operationID: pipeParent, body: pipeStopAdvanceBody(pipeParent, "cleanup_intent"), noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(advance, pipeOp, pipeStopAdvanceBody(pipeParent, "cleanup_intent"))...)

	const refuse = "computer.stop.refuse"
	refuseBody := `{"parentOperationId":"` + pipeParent + `"}`
	cases = append(cases, pipeInvalidCases(refuse, true, refuseBody,
		`{"parentOperationId":""}`, `{"parentOperationId":5}`, `{"parentOperationId":"!bad"}`, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "refuse/success", method: refuse, operationID: pipeOp, body: refuseBody,
			want: ok(`{"parentOperationId":"` + pipeParent + `","phase":"refused_before_stop"}`)},
		hostPipeCase{name: "refuse/parent-is-this-request", method: refuse, operationID: pipeParent, body: refuseBody,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "refuse/parent-is-this-request/no-owner", method: refuse, operationID: pipeParent, body: refuseBody, noOwner: true,
			want: hostPipeWant{unavailable: true}},
	)
	cases = append(cases, pipeStopFailures(refuse, pipeOp, refuseBody)...)
	return cases
}

func TestComputerStopHostPipeMethods(t *testing.T) {
	for _, c := range hostPipeStopCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handlers hand the owner exactly the decoded request, and nothing else.
func TestComputerStopHostPipeForwardsTheDecodedRequest(t *testing.T) {
	admitted := runHostPipeCase(t, hostPipeCase{method: "computer.stop.admit", operationID: pipeOp, body: pipeStopAdmitBody(pipeOp),
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeOp + `","phase":"stop_intent","first":true,"stopEffectId":"` + pipeStopEffect + `","runtimeId":"runtime-1","backendGeneration":"backend-1","buildId":"` + pipeDigest("c") + `"}`}})
	got := admitted.stop.began
	if got.OperationID != pipeOp || got.RequestDigest != pipeDigest("a") || got.CommandKind != "computer.update-commands" || got.CommandDigest != pipeDigest("b") ||
		got.Purpose != "workspace-change" || got.ConsentDigest != pipeDigest("c") || got.ExpectedRevision != "3" || got.ComputerGeneration != "7" ||
		got.SettingsDigest != pipeDigest("d") || got.StopEffectID != pipeStopEffect || got.SettingsEffectID != pipeSettingsEffect || got.CleanupEffectID != pipeCleanupEffect {
		t.Fatalf("admission was not forwarded: %+v", got)
	}

	closure := `{"effectId":"effect-1","backendGeneration":"backend-1","runtimeId":"runtime-1","lifecycleId":"life-1","stopRevision":"4","preparationRevision":"5","closureOperationId":"close-1","closureDigest":"` + pipeDigest("e") + `"}`
	acked := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"stop_ack","closure":` + closure + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"stop_ack","delivery":"not_recorded"}`}})
	if len(acked.stopLink.verified) != 1 || acked.stopLink.verified[0] != [5]string{pipeParent, "close-1", pipeDigest("e"), "backend-1", "runtime-1"} ||
		len(acked.stop.advanced) != 1 || acked.stop.advanced[0].Closure == nil || acked.stop.advanced[0].Closure.LifecycleID != "life-1" || acked.stop.advanced[0].Closure.StopRevision != "4" {
		t.Fatalf("closure was not forwarded: %+v %+v", acked.stopLink.verified, acked.stop.advanced)
	}
	plan := `{"effectId":"effect-2","expectedRevision":"1","expectedDigest":"` + pipeDigest("a") + `","nextRevision":"2","nextDigest":"` + pipeDigest("b") + `","computerGeneration":"7","connectorGeneration":"1","consentDigest":"` + pipeDigest("c") + `"}`
	planned := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"settings_intent","settingsIntent":` + plan + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"settings_intent","delivery":"not_recorded"}`}})
	if len(planned.stop.advanced) != 1 || planned.stop.advanced[0].SettingsIntent == nil || planned.stop.advanced[0].SettingsIntent.NextRevision != "2" || planned.stop.advanced[0].SettingsIntent.EffectID != "effect-2" {
		t.Fatalf("settings intent was not forwarded: %+v", planned.stop.advanced)
	}
	receipt := `{"effectId":"effect-3","revision":"2","documentDigest":"` + pipeDigest("e") + `","computerGeneration":"7","connectorGeneration":"1","consentDigest":"` + pipeDigest("c") + `"}`
	settled := runHostPipeCase(t, hostPipeCase{method: "computer.stop.advance", operationID: pipeOp,
		body: `{"parentOperationId":"` + pipeParent + `","phase":"settings_ack","settingsAck":` + receipt + `}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"settings_ack","delivery":"not_recorded"}`}})
	if len(settled.stop.advanced) != 1 || settled.stop.advanced[0].SettingsAck == nil || settled.stop.advanced[0].SettingsAck.EffectID != "effect-3" {
		t.Fatalf("settings ack was not forwarded: %+v", settled.stop.advanced)
	}

	refused := runHostPipeCase(t, hostPipeCase{method: "computer.stop.refuse", operationID: pipeOp, body: `{"parentOperationId":"` + pipeParent + `"}`,
		want: hostPipeWant{status: "ok", data: `{"parentOperationId":"` + pipeParent + `","phase":"refused_before_stop"}`}})
	if len(refused.stop.refused) != 1 || refused.stop.refused[0] != pipeParent {
		t.Fatalf("refusal was not forwarded: %+v", refused.stop.refused)
	}
}

const pipeCheckID = "77777777-7777-4777-8777-777777777777"

func pipeCheckClaimBody(op string) string {
	return `{"operationId":"` + op + `","fingerprint":"` + pipeDigest("a") + `"}`
}

func pipeCheckPrepareBody(op string) string {
	return `{"operationId":"` + op + `","mode":"status","appName":"Farol","model":"temporary-instant","tunnelId":"tunnel-1","workspaceId":"ws-1","challengeDigest":"` + pipeDigest("d") +
		`","computerGeneration":"7","documentDigest":"` + pipeDigest("e") + `"}`
}

func pipeCheckAdvanceBody(op, stage string) string {
	return `{"operationId":"` + op + `","stage":"` + stage + `"}`
}

func pipeCheckScope(checkID string) *check.Scope {
	return &check.Scope{Mode: check.Status, ScopeDigest: pipeDigest("1"), PromptDigest: pipeDigest("2"), DocumentDigest: pipeDigest("e"), CheckID: checkID}
}

func pipeCheckEntry(phase check.Phase, scope *check.Scope) check.Entry {
	return check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: phase, Scope: scope}
}

// pipeCheckFailures are the owner failures the connection-check outcome maps,
// with the outcome each one reaches. The classification order is observable:
// a refusal wins over an unknown outcome and an unrecorded Send over a plain
// unknown. An unclassified failure is passed through.
func pipeCheckFailures(method, op, body string, onlyUnknown bool) []hostPipeCase {
	unknown := func(code string) hostPipeWant { return hostPipeWant{status: "unknown", code: code} }
	cases := []hostPipeCase{
		{name: "owner-unknown", method: method, operationID: op, body: body, err: check.ErrUnknown, want: unknown(pipeCheckUnknown)},
		{name: "no-owner", method: method, operationID: op, body: body, noOwner: true, want: hostPipeWant{unavailable: true}},
	}
	if onlyUnknown {
		return cases
	}
	return append(cases,
		hostPipeCase{name: "owner-refused", method: method, operationID: op, body: body, err: check.ErrRefused, want: hostPipeWant{status: "refused", code: pipeCheckRefused}},
		hostPipeCase{name: "owner-send-unrecorded", method: method, operationID: op, body: body, err: errors.Join(check.ErrUnknown, check.ErrSendUnrecorded), want: unknown(pipeCheckUnrecorded)},
		hostPipeCase{name: "owner-send-unrecorded-alone", method: method, operationID: op, body: body, err: check.ErrSendUnrecorded, want: unknown(pipeCheckUnrecorded)},
		hostPipeCase{name: "refused-wins-over-unknown", method: method, operationID: op, body: body, err: errors.Join(check.ErrRefused, check.ErrUnknown), want: hostPipeWant{status: "refused", code: pipeCheckRefused}},
		hostPipeCase{name: "owner-unclassified-passes-through", method: method, operationID: op, body: body, err: errors.New("journal write failed"), want: hostPipeWant{passErr: true}},
	)
}

func hostPipeCheckCases() []hostPipeCase {
	ok := func(data string) hostPipeWant { return hostPipeWant{status: "ok", data: data} }
	var cases []hostPipeCase

	const claim = "computer.check.claim"
	cases = append(cases, pipeInvalidCases(claim, true, pipeCheckClaimBody(pipeOp),
		`{"operationId":"`+pipeOp+`"}`,
		strings.Replace(pipeCheckClaimBody(pipeOp), pipeDigest("a"), strings.Repeat("A", 64), 1),
		strings.Replace(pipeCheckClaimBody(pipeOp), pipeDigest("a"), "short", 1),
		pipeCheckClaimBody("!bad"),
	)...)
	cases = append(cases,
		hostPipeCase{name: "claim/first", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeOp),
			entry: check.Entry{Request: check.Request{OperationID: pipeOp}, Phase: check.Claimed},
			want:  ok(`{"operationId":"` + pipeOp + `","phase":"claimed","first":true}`)},
		hostPipeCase{name: "claim/replay", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeOp), notFirst: true,
			entry: check.Entry{Request: check.Request{OperationID: pipeOp}, Phase: check.SendAcknowledged},
			want:  ok(`{"operationId":"` + pipeOp + `","phase":"send_acknowledged","first":false}`)},
		hostPipeCase{name: "claim/body-identity-differs", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeParent),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "claim/body-identity-differs/no-owner", method: claim, operationID: pipeOp, body: pipeCheckClaimBody(pipeParent), noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(claim, pipeOp, pipeCheckClaimBody(pipeOp), false)...)

	const prepare = "computer.check.prepare"
	body := pipeCheckPrepareBody(pipeParent)
	cases = append(cases, pipeInvalidCases(prepare, true, body,
		`{"operationId":"`+pipeParent+`"}`,
		strings.Replace(body, `"status"`, `"other"`, 1),
		strings.Replace(body, "temporary-instant", "other-model", 1),
		strings.Replace(body, `"appName":"Farol"`, `"appName":""`, 1),
		strings.Replace(body, `"computerGeneration":"7"`, `"computerGeneration":"07"`, 1),
		strings.Replace(body, `"workspaceId":"ws-1",`, `"workspaceId":"ws-1","challenge":"has space",`, 1),
		strings.Replace(body, `"workspaceId":"ws-1",`, `"workspaceId":"ws-1","attachmentDigest":"short",`, 1),
		strings.Replace(body, pipeDigest("e"), "short", 1),
	)...)
	cases = append(cases,
		hostPipeCase{name: "prepare/with-check-id", method: prepare, operationID: pipeOp, body: body, prompt: "the prompt",
			entry: check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: check.Prepared, Scope: pipeCheckScope(pipeCheckID)},
			want: ok(`{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","checkId":"` + pipeCheckID + `","prompt":"the prompt","promptDigest":"` + pipeDigest("2") +
				`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`)},
		hostPipeCase{name: "prepare/without-check-id", method: prepare, operationID: pipeOp, body: body, prompt: "",
			entry: check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: check.Prepared, Scope: pipeCheckScope("")},
			want: ok(`{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","prompt":"","promptDigest":"` + pipeDigest("2") +
				`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`)},
		hostPipeCase{name: "prepare/body-identity-is-this-request", method: prepare, operationID: pipeParent, body: body,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "prepare/body-identity-is-this-request/no-owner", method: prepare, operationID: pipeParent, body: body, noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(prepare, pipeOp, body, false)...)

	const advance = "computer.check.advance"
	cases = append(cases, pipeInvalidCases(advance, true, pipeCheckAdvanceBody(pipeParent, "dispatch"),
		`{"operationId":"`+pipeParent+`"}`,
		pipeCheckAdvanceBody(pipeParent, "send"),
		pipeCheckAdvanceBody(pipeParent, ""),
		pipeCheckAdvanceBody("!bad", "dispatch"),
	)...)
	sent := pipeCheckEntry(check.SendAcknowledged, pipeCheckScope(pipeCheckID))
	cases = append(cases,
		hostPipeCase{name: "advance/dispatch", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			entry: pipeCheckEntry(check.DispatchIntent, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"dispatch_intent","sendAuthorized":true}`)},
		hostPipeCase{name: "advance/sent", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "sent"), entry: sent,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/unknown", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "unknown"),
			entry: pipeCheckEntry(check.OutcomeUnknown, pipeCheckScope(pipeCheckID)),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"outcome_unknown","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/confirm", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "confirm"), observed: &sent,
			entry: check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: check.Verified, Scope: pipeCheckScope(pipeCheckID), Receipt: &check.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: "receipt-digest"}},
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"verified","sendAuthorized":false,"receiptDigest":"receipt-digest"}`)},
		hostPipeCase{name: "advance/refuse", method: advance, operationID: pipeOp, body: pipeCheckAdvanceBody(pipeParent, "refuse"),
			entry: pipeCheckEntry(check.RefusedBeforeSend, nil),
			want:  ok(`{"operationId":"` + pipeParent + `","phase":"refused_before_send","sendAuthorized":false}`)},
		hostPipeCase{name: "advance/body-identity-is-this-request", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"),
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
		hostPipeCase{name: "advance/body-identity-is-this-request/no-owner", method: advance, operationID: pipeParent, body: pipeCheckAdvanceBody(pipeParent, "dispatch"), noOwner: true,
			want: hostPipeWant{status: "refused", code: pipeInvalid}},
	)
	cases = append(cases, pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, "dispatch"), true)...)
	for _, stage := range []string{"sent", "unknown", "confirm", "refuse"} {
		for _, c := range pipeCheckFailures(advance, pipeOp, pipeCheckAdvanceBody(pipeParent, stage), false) {
			if c.noOwner {
				continue
			}
			c.name = stage + "/" + c.name
			if stage == "confirm" {
				c.observed = &sent
			}
			cases = append(cases, c)
		}
	}

	const observe = "computer.check.observe"
	observeBody := `{"operationId":"` + pipeParent + `"}`
	cases = append(cases, pipeInvalidCases(observe, false, observeBody, `{"operationId":""}`, `{"operationId":5}`, `{"operationId":"!bad"}`, `{}`)...)
	cases = append(cases,
		hostPipeCase{name: "observe/without-scope", method: observe, body: observeBody, entry: pipeCheckEntry(check.Claimed, nil),
			want: ok(`{"operationId":"` + pipeParent + `","phase":"claimed","delivery":"not_recorded","receiptAvailable":false}`)},
		hostPipeCase{name: "observe/verified", method: observe, body: observeBody,
			entry:     check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: check.Verified, Scope: pipeCheckScope(pipeCheckID), Receipt: &check.Receipt{CheckID: pipeCheckID, Kind: "status", Digest: "receipt-digest"}},
			available: true,
			want:      ok(`{"operationId":"` + pipeParent + `","phase":"verified","mode":"status","checkId":"` + pipeCheckID + `","receiptDigest":"receipt-digest","delivery":"not_recorded","receiptAvailable":true}`)},
		hostPipeCase{name: "observe/late-proof-available", method: observe, body: observeBody, entry: pipeCheckEntry(check.OutcomeUnknown, pipeCheckScope("")), available: true,
			want: ok(`{"operationId":"` + pipeParent + `","phase":"outcome_unknown","mode":"status","delivery":"not_recorded","receiptAvailable":true}`)},
		hostPipeCase{name: "observe/no-proof", method: observe, body: observeBody, entry: pipeCheckEntry(check.SendAcknowledged, pipeCheckScope(pipeCheckID)),
			want: ok(`{"operationId":"` + pipeParent + `","phase":"send_acknowledged","mode":"status","checkId":"` + pipeCheckID + `","delivery":"not_recorded","receiptAvailable":false}`)},
	)
	cases = append(cases, pipeCheckFailures(observe, "", observeBody, false)...)
	return cases
}

func TestComputerCheckHostPipeMethods(t *testing.T) {
	for _, c := range hostPipeCheckCases() {
		t.Run(c.method+"/"+c.name, func(t *testing.T) { runHostPipeCase(t, c) })
	}
}

// The handlers hand the owner exactly the decoded request, and each advance
// stage reaches its own single owner step.
func TestComputerCheckHostPipeForwardsTheDecodedRequest(t *testing.T) {
	claimed := runHostPipeCase(t, hostPipeCase{method: "computer.check.claim", operationID: pipeOp, body: pipeCheckClaimBody(pipeOp),
		entry: check.Entry{Request: check.Request{OperationID: pipeOp}, Phase: check.Claimed},
		want:  hostPipeWant{status: "ok", data: `{"operationId":"` + pipeOp + `","phase":"claimed","first":true}`}})
	if claimed.checkSide.claimed != (check.Request{OperationID: pipeOp, Fingerprint: pipeDigest("a"), ProfileID: "profile-1", OwnerID: "owner-1", ComputerID: "computer-1"}) {
		t.Fatalf("claim was not forwarded: %+v", claimed.checkSide.claimed)
	}

	prepared := runHostPipeCase(t, hostPipeCase{method: "computer.check.prepare", operationID: pipeOp, body: pipeCheckPrepareBody(pipeParent), prompt: "the prompt",
		entry: check.Entry{Request: check.Request{OperationID: pipeParent}, Phase: check.Prepared, Scope: pipeCheckScope(pipeCheckID)},
		want: hostPipeWant{status: "ok", data: `{"operationId":"` + pipeParent + `","phase":"prepared","mode":"status","checkId":"` + pipeCheckID + `","prompt":"the prompt","promptDigest":"` + pipeDigest("2") +
			`","scopeDigest":"` + pipeDigest("1") + `","documentDigest":"` + pipeDigest("e") + `"}`}})
	scope := prepared.checkSide.prepared
	if scope.Mode != check.Status || scope.AppName != "Farol" || scope.Model != "temporary-instant" || scope.TunnelID != "tunnel-1" || scope.WorkspaceID != "ws-1" ||
		scope.ChallengeDigest != pipeDigest("d") || scope.ComputerGeneration != "7" || scope.DocumentDigest != pipeDigest("e") || scope.AttachmentDigest != pipeDigest("f") {
		t.Fatalf("selection was not forwarded: %+v", scope)
	}

	sent := pipeCheckEntry(check.SendAcknowledged, pipeCheckScope(pipeCheckID))
	for _, c := range []struct {
		stage string
		phase check.Phase
		entry check.Entry
	}{
		{"dispatch", check.DispatchIntent, pipeCheckEntry(check.DispatchIntent, pipeCheckScope(pipeCheckID))},
		{"sent", check.SendAcknowledged, sent},
		{"unknown", check.OutcomeUnknown, pipeCheckEntry(check.OutcomeUnknown, nil)},
		{"confirm", check.Verified, pipeCheckEntry(check.Verified, nil)},
		{"refuse", check.RefusedBeforeSend, pipeCheckEntry(check.RefusedBeforeSend, nil)},
	} {
		t.Run(c.stage, func(t *testing.T) {
			got := newHostPipe(&hostPipeCase{method: "computer.check.advance", entry: c.entry, observed: &sent})
			out, err := got.ingress.Methods()["computer.check.advance"].Handle(context.Background(),
				desktop.Request{OperationID: pipeOp, Body: []byte(pipeCheckAdvanceBody(pipeParent, c.stage))})
			if err != nil || out == nil || out.Status != "ok" {
				t.Fatalf("stage failed: %#v %v", out, err)
			}
			if len(got.checkSide.phases) != 1 || got.checkSide.phases[0] != c.phase {
				t.Fatalf("stage reached the wrong owner step: %v", got.checkSide.phases)
			}
			if c.stage == "confirm" && (got.checkSide.receipts[0] == nil || got.checkSide.receipts[0].Digest != "native-digest") {
				t.Fatalf("confirm lost the native receipt: %+v", got.checkSide.receipts[0])
			}
		})
	}
}
