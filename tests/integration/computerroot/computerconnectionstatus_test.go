package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"

	"connectrpc.com/connect/v2"
	client "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	checkrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/check"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Actual durable Go attempt owner and connector slot, with disposable storage
// and scripted endpoint/native ports. The Setup/public MCP seam is exercised
// separately in connection-check-main.test.ts; this is not provider evidence.
func TestExistingAttachmentCheckUsesDurableOwnerAndExactStatusID(t *testing.T) {
	previousBuildID := BuildID
	BuildID = strings.Repeat("b", 64)
	defer func() { BuildID = previousBuildID }()
	s, journal, native, opened := verificationOpen(t)
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{
		Challenge: "visible-challenge", WorkspaceId: "work", CallId: "existing-attachment",
	})
	_ = verificationState(t, out, err)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "farol-state", "go-core", "computer")
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, journal.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	owner, timers := heldCheck(t, store, s, statusReady(t))
	id := "0311add3-b03c-4f89-b916-aea6a0a39242"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	prepared, prompt, err := owner.Prepare(ctx, id, client.ConnectionCheckSelection{
		Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	})
	if err != nil || prepared.Scope == nil || prepared.Scope.CheckID == "" ||
		strings.Contains(prompt, prepared.Scope.CheckID) ||
		!strings.Contains(prompt, "with no arguments") {
		t.Fatal("original Go prompt/nonce", err)
	}
	// Preparation arms nothing: the slot's socket does not acknowledge the
	// prepared check even when its exact ID is asked for.
	exact := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding, CheckId: &prepared.Scope.CheckID}
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verification"], exact)
	if state := verificationState(t, out, err); state.CheckId != nil || receiptNow(t, owner, s, id) {
		t.Fatal("saved attachment or preparation counted as fresh evidence")
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("durable dispatch arm", err)
	}
	query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding, CheckId: &prepared.Scope.CheckID}
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], query)
	if host := verificationState(t, out, err); host.CheckId != nil || receiptNow(t, owner, s, id) {
		t.Fatal("host observation acknowledged a provider call")
	}
	wrong := "49a0cb44-5c67-4aae-9b56-41db024507d3"
	wrongQuery := query
	wrongQuery.CheckId = &wrong
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verification"], wrongQuery)
	if state := verificationState(t, out, err); state.CheckId != nil || receiptNow(t, owner, s, id) {
		t.Fatal("wrong provider ID accepted")
	}
	if receiptNow(t, owner, s, id) {
		t.Fatal("uncorrelated receipt confirmed")
	}
	// ChatGPT's cached schema sends {}: a public call acknowledges once this
	// check's own Send was durably recorded.
	if _, err = owner.RecordSend(ctx, id); err != nil {
		t.Fatal("send acknowledgement", err)
	}
	passive := query
	passive.CheckId = nil
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verification"], passive)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !receiptNow(t, owner, s, id) {
		t.Fatal("argument-free provider call was not observed")
	}
	confirmed := ended(t, owner, id, timers.tick)
	if confirmed.Phase != check.Verified || confirmed.Receipt == nil || confirmed.Receipt.CheckID != prepared.Scope.CheckID {
		t.Fatal("original receipt not confirmed", confirmed.Phase)
	}
	if native.calls != 1 {
		t.Fatal("status repeated native verification", native.calls)
	}
	if _, err = owner.Arm(ctx, id); err == nil {
		t.Fatal("verified operation authorized another Send")
	}
	// The owner may repeat the check as often as they like.
	again := "7f1d2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b"
	selection := client.ConnectionCheckSelection{
		Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	}
	for i, next := range []string{again, "8a2e3b4c-5d6e-4f70-9a1b-2c3d4e5f6a7b"} {
		if _, first, err := owner.Claim(ctx, next, strings.Repeat(string(rune('b'+i)), 64)); err != nil || !first {
			t.Fatal("repeated check was blocked", i, first, err)
		}
		if _, _, err = owner.Prepare(ctx, next, selection); err != nil {
			t.Fatal("repeated check prepare", i, err)
		}
		// The previous attempt ended unknown without a receipt; the slot is
		// re-armed for the new check instead of staying locked.
		if _, err = owner.Arm(ctx, next); err != nil {
			t.Fatal("repeated check arm", i, err)
		}
		if got := ended(t, owner, next, timers.window); got.Phase != check.OutcomeUnknown {
			t.Fatal("unknown outcome", i, got.Phase)
		}
	}
}

// Uses the existing Root/endpoint fixture. Not an actual external MCP witness.
func TestConnectorSocketRegistersBoundReadOnlyVerificationObservation(t *testing.T) {
	f := newCheckNativeFixture(t, false)
	s, native, endpoint, opened := f.s, f.native, f.endpoint, f.opened
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	method, ok := endpoint.methods["computer.connector.verification"]
	if !ok {
		t.Fatal("connector socket must advertise its bound observation method")
	}
	query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	out, err := verificationInvoke(t, method, query)
	initial := verificationState(t, out, err)
	if initial.Receipt != nil || native.calls != 0 {
		t.Fatal("status performed List or invented proof")
	}
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "initial-proof"})
	proof := verificationState(t, out, err)
	if proof.Receipt == nil || native.calls != 1 {
		t.Fatal("fixture needs exactly one original verification")
	}
	for i := 0; i < 3; i++ {
		out, err = verificationInvoke(t, method, query)
		observed := verificationState(t, out, err)
		if observed.Receipt == nil || *observed.Receipt != *proof.Receipt || native.calls != 1 {
			t.Fatal("status repeated List or changed retained proof")
		}
	}
	// The original Go owner arms a fresh status check on this slot.
	f.recordProof()
	if err := s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
		t.Fatal(err)
	}
	armedID := checkID
	checkedQuery := query
	checkedQuery.CheckId = &armedID
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], checkedQuery)
	armed := verificationState(t, out, err)
	if armed.CheckId != nil {
		t.Fatal("desktop observation fabricated a socket acknowledgement")
	}
	out, err = verificationInvoke(t, method, otherWrongQuery(query))
	if wrongState := verificationState(t, out, err); wrongState.CheckId != nil {
		t.Fatal("wrong socket nonce acknowledged the check")
	}
	out, err = verificationInvoke(t, method, checkedQuery)
	checked := verificationState(t, out, err)
	if checked.CheckId == nil || *checked.CheckId != armedID || *checked.Receipt != *proof.Receipt || native.calls != 1 {
		t.Fatal("matching socket check failed or changed retained proof")
	}
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], checkedQuery)
	observed := verificationState(t, out, err)
	if observed.CheckId == nil || *observed.CheckId != armedID {
		t.Fatal("desktop failed to observe matching acknowledgement")
	}
	otherID := checkOtherID
	otherQuery := query
	otherQuery.CheckId = &otherID
	out, err = verificationInvoke(t, method, otherQuery)
	independent := verificationState(t, out, err)
	if independent.CheckId != nil {
		t.Fatal("unarmed nonce was acknowledged")
	}
	// The old original is retired and a fresh original owner arms the next.
	if err := s.RetireOriginalConnectionCheck(context.Background(), checkParent, f.scope(connectorcheck.Status, checkID)); err != nil {
		t.Fatal(err)
	}
	if err := s.ArmOriginalStatusCheck(context.Background(), checkOtherParent, checkOtherID, f.scope(connectorcheck.Status, checkOtherID)); err != nil {
		t.Fatal(err)
	}
	out, err = verificationInvoke(t, method, checkedQuery)
	late := verificationState(t, out, err)
	if late.CheckId != nil {
		t.Fatal("late prior nonce acknowledged the newer check")
	}
	out, err = verificationInvoke(t, method, otherQuery)
	_ = verificationState(t, out, err)
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], otherQuery)
	observed = verificationState(t, out, err)
	if observed.CheckId == nil || *observed.CheckId != otherID || native.calls != 1 {
		t.Fatal("current original acknowledgement missing")
	}
	// An old endpoint's method cannot reach another slot with the same
	// binding. No host sequence installs such a copy; the session test
	// TestObserveVerificationRefusesBeforeAnyEffectAndAcknowledgesNothingOnFailure
	// ("another slot") pins the slot-identity refusal, and
	// TestOldSocketAfterCloseAndOpenCannotConfirmTheNewSlotStatus covers the
	// reachable Close and Open.
	if native.calls != 1 {
		t.Fatal("refused status performed native List")
	}
}

func TestConnectorSocketObservationRechecksCurrentAuthority(t *testing.T) {
	for _, mode := range []string{"revoked", "host-withdrawn", "expired", "startup-unknown", "closing", "crossed-binding", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, native, endpoint, input := newConnectorFixture(t)
			opened := connectorOpen(t, s, "open", input)
			t.Cleanup(func() { _ = s.Shutdown() })
			query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
			ctx := context.Background()
			switch mode {
			case "revoked":
				journal.RevokeParticipant(opened.Execution.ParticipantId)
			case "host-withdrawn":
				_, _ = s.root.rootState().Withdraw()
			case "expired":
				journal.clock.now = journal.clock.now.Add(24 * time.Hour)
			case "startup-unknown":
				if _, err := s.Close(ctx, "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
					t.Fatal(err)
				}
				input.RuntimeId = "runtime-uncertain"
				query.Binding = endpoint.openUncertain(t, s, "reopen-uncertain", input).Endpoint.Binding
			case "closing":
				endpoint.closeFails(t, s)
			case "crossed-binding":
				query.Binding.RuntimeId = "foreign"
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			raw, _ := json.Marshal(query)
			out, err := endpoint.methods["computer.connector.verification"].Handle(ctx, envelope.Request{RequestID: "observe", Body: raw})
			if err == nil && out != nil && out.Status == "ok" {
				t.Fatal("invalid current authority disclosed observation")
			}
			if native.calls != 0 {
				t.Fatal("observation invoked native List")
			}
		})
	}
}

func otherWrongQuery(q wire.ComputerConnectorVerificationQuery) wire.ComputerConnectorVerificationQuery {
	wrong := "not-the-armed-check"
	q.CheckId = &wrong
	return q
}

// A cached ChatGPT connector schema sends {}, so an argument-free call carries
// no nonce. It may count for the armed check only after that check's own Send
// was durably acknowledged: a call that arrives between Arm and Send, such as
// a delayed call from a superseded attempt, cannot be this check's prompt.
func TestArgumentFreeStatusCallCountsOnlyAfterThisChecksSend(t *testing.T) {
	previousBuildID := BuildID
	BuildID = strings.Repeat("b", 64)
	defer func() { BuildID = previousBuildID }()
	s, journal, _, opened := verificationOpen(t)
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{
		Challenge: "visible-challenge", WorkspaceId: "work", CallId: "existing-attachment",
	})
	_ = verificationState(t, out, err)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "farol-state", "go-core", "computer")
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, journal.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	owner, timers := heldCheck(t, store, s, statusReady(t))
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	selection := client.ConnectionCheckSelection{
		Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	}
	socket := connectorEndpointOf(t, s).methods["computer.connector.verification"]
	argumentFree := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	armed := func(id, fingerprint string) check.Entry {
		t.Helper()
		if _, first, err := owner.Claim(ctx, id, fingerprint); err != nil || !first {
			t.Fatal("claim", id, first, err)
		}
		prepared, _, err := owner.Prepare(ctx, id, selection)
		if err != nil || prepared.Scope == nil || prepared.Scope.CheckID == "" {
			t.Fatal("prepare", id, err)
		}
		if _, err = owner.Arm(ctx, id); err != nil {
			t.Fatal("arm", id, err)
		}
		return prepared
	}
	earlier := "0311add3-b03c-4f89-b916-aea6a0a39242"
	armed(earlier, strings.Repeat("a", 64))
	if _, err = owner.RecordSend(ctx, earlier); err != nil {
		t.Fatal("earlier send", err)
	}
	// The owner clicks again before the earlier call arrived. The earlier
	// attempt is superseded as unknown and the slot is armed for the new one.
	later := "7f1d2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b"
	prepared := armed(later, strings.Repeat("c", 64))
	if prior, ok, err := store.CheckStatus(ctx, earlier); err != nil || !ok || prior.Phase != check.OutcomeUnknown {
		t.Fatal("earlier attempt was not superseded as unknown", prior.Phase, err)
	}
	// A delayed argument-free call from the earlier prompt now arrives. The
	// newer check's Send has not been acknowledged, so it cannot be its call.
	out, err = verificationInvoke(t, socket, argumentFree)
	if state := verificationState(t, out, err); state.CheckId != nil || receiptNow(t, owner, s, later) {
		t.Fatal("an argument-free call before this check's Send acknowledged it")
	}
	if receiptNow(t, owner, s, later) {
		t.Fatal("a call before Send confirmed the newer check")
	}
	if _, err = owner.RecordSend(ctx, later); err != nil {
		t.Fatal("later send", err)
	}
	// A wrong explicit ID still never acknowledges, even after Send.
	out, err = verificationInvoke(t, socket, otherWrongQuery(argumentFree))
	if state := verificationState(t, out, err); state.CheckId != nil || receiptNow(t, owner, s, later) {
		t.Fatal("wrong provider ID accepted after Send")
	}
	// The trusted host observation can never acknowledge, with or without ID.
	hostQuery := argumentFree
	hostQuery.CheckId = &prepared.Scope.CheckID
	for _, q := range []wire.ComputerConnectorVerificationQuery{argumentFree, hostQuery} {
		out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], q)
		if state := verificationState(t, out, err); state.CheckId != nil || receiptNow(t, owner, s, later) {
			t.Fatal("host observation acknowledged the check")
		}
	}
	out, err = verificationInvoke(t, socket, argumentFree)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !receiptNow(t, owner, s, later) {
		t.Fatal("argument-free call after this check's Send was not observed")
	}
	confirmed := ended(t, owner, later, timers.tick)
	if confirmed.Phase != check.Verified || confirmed.Receipt == nil || confirmed.Receipt.CheckID != prepared.Scope.CheckID {
		t.Fatal("newer check was not confirmed", confirmed.Phase)
	}
	if prior, _, _ := store.CheckStatus(ctx, earlier); prior.Phase != check.OutcomeUnknown {
		t.Fatal("superseded attempt changed", prior.Phase)
	}
}

// A durably recorded Send whose acknowledgement window cannot be opened in
// the connector slot (here: a newer check has armed the slot for another
// parent) ends the check unknown at once, with a classified reason, instead
// of silently timing out later.
func TestUnrecordedStatusSendEndsTheCheckUnknownWithAReason(t *testing.T) {
	f := newCheckNativeFixture(t, true) // sets and restores the build digest
	s, journal, opened := f.s, f.journal, f.opened
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "farol-state", "go-core", "computer")
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, journal.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	owner, timers := heldCheck(t, store, s, statusReady(t))
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	id := "0311add3-b03c-4f89-b916-aea6a0a39242"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	if _, _, err = owner.Prepare(ctx, id, client.ConnectionCheckSelection{
		Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	}); err != nil {
		t.Fatal("prepare", err)
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("arm", err)
	}
	// A newer check arms the slot for another parent, so the slot refuses to
	// record this check's Send. The test now proves the refusal for a slot
	// that moved on; the closing-slot refusal it reached before is pinned by
	// the session test TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent.
	if err := s.ArmOriginalStatusCheck(ctx, checkOtherParent, checkOtherID, f.scope(connectorcheck.Status, checkOtherID)); err != nil {
		t.Fatal(err)
	}
	// The explicit host-pipe advance carries the recorded Send to the real owner
	// and maps its classified failure to the outcome the caller sees. The
	// recorder keeps the owner's own error, so one Send proves both the
	// classification and the outcome.
	recorder := &recordSendRecorder{Owner: owner}
	outcome, err := checkMethods(t, recorder)["computer.check.advance"].Handle(ctx, envelope.Request{
		OperationID: "0311add3-b03c-4f89-b916-aea6a0a39243",
		Body:        []byte(`{"operationId":"` + id + `","stage":"sent"}`),
	})
	if !errors.Is(recorder.err, check.ErrUnknown) || !errors.Is(recorder.err, check.ErrSendUnrecorded) {
		t.Fatal("an unrecorded Send was swallowed or not classified", recorder.err)
	}
	if err != nil || outcome == nil || outcome.Status != "unknown" ||
		outcome.Code != "computer_connection_check_send_unrecorded" {
		t.Fatal("the reason is not visible in the check outcome", outcome, err)
	}
	if e, ok, err := store.CheckStatus(ctx, id); err != nil || !ok || e.Phase != check.OutcomeUnknown {
		t.Fatal("the journal does not show the check ended unknown", e.Phase, err)
	}
	out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding})
	if state := verificationState(t, out, err); state.CheckId != nil {
		t.Fatal("an argument-free call acknowledged a check whose Send was not recorded")
	}
	if got := ended(t, owner, id, timers.tick); got.Phase != check.OutcomeUnknown {
		t.Fatal("an unknown check was confirmed", got.Phase)
	}
}

// checkMethods are the check's desktop methods over owner, opened as boot does.
func checkMethods(t *testing.T, owner checkrpc.Owner) map[string]envelope.Method {
	t.Helper()
	methods, err := invocation.Open(invocation.Group{
		Register:   func(server *connect.Server) { checkrpc.New(owner).Register(server) },
		Procedures: []string{computerv1connect.CheckServiceAdvanceProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{checkrpc.Methods(opened)}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return methods
}

// recordSendRecorder keeps the real owner's RecordSend error for assertion.
type recordSendRecorder struct {
	*checksvc.Owner
	err error
}

func (r *recordSendRecorder) RecordSend(ctx context.Context, id string) (check.Entry, error) {
	e, err := r.Owner.RecordSend(ctx, id)
	r.err = err
	return e, err
}

// NF-1512-STATE: after Close and a new Open, the closed slot's socket method
// stays bound to that closed slot. A late callback from the old endpoint can
// neither observe the new slot nor acknowledge or confirm its armed status
// check, with or without the exact check ID; the new socket still can.
func TestOldSocketAfterCloseAndOpenCannotConfirmTheNewSlotStatus(t *testing.T) {
	previousBuildID := BuildID
	BuildID = strings.Repeat("b", 64)
	defer func() { BuildID = previousBuildID }()
	s, journal, _, endpoint, input := newConnectorFixture(t)
	hash := sha256.Sum256([]byte("visible-challenge"))
	value := hex.EncodeToString(hash[:])
	input.ChallengeSha256 = &value
	first := connectorOpen(t, s, "open", input)
	oldSocket := endpoint.methods["computer.connector.verification"]
	if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: first.Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	opened := connectorOpen(t, s, "reopen", input)
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	newSocket := endpoint.methods["computer.connector.verification"]
	ctx := context.Background()
	out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{
		Challenge: "visible-challenge", WorkspaceId: "work", CallId: "reopened-attachment",
	})
	_ = verificationState(t, out, err)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "farol-state", "go-core", "computer")
	if err = os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, journal.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	owner, timers := heldCheck(t, store, s, statusReady(t))
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("reopened proof", err)
	}
	id := "0311add3-b03c-4f89-b916-aea6a0a39244"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	prepared, _, err := owner.Prepare(ctx, id, client.ConnectionCheckSelection{
		Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	})
	if err != nil || prepared.Scope == nil || prepared.Scope.CheckID == "" {
		t.Fatal("prepare", err)
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("arm", err)
	}
	if _, err = owner.RecordSend(ctx, id); err != nil {
		t.Fatal("send", err)
	}
	argumentFree := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	exact := argumentFree
	exact.CheckId = &prepared.Scope.CheckID
	for _, q := range []wire.ComputerConnectorVerificationQuery{argumentFree, exact} {
		out, err = verificationInvoke(t, oldSocket, q)
		if err == nil && out != nil && out.Status == "ok" || receiptNow(t, owner, s, id) {
			t.Fatal("the closed slot's socket observed or acknowledged the new slot", out, err)
		}
	}
	if receiptNow(t, owner, s, id) {
		t.Fatal("an old socket callback confirmed the new slot's check")
	}
	out, err = verificationInvoke(t, newSocket, argumentFree)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !receiptNow(t, owner, s, id) {
		t.Fatal("the new slot's own socket was not observed")
	}
	if confirmed := ended(t, owner, id, timers.tick); confirmed.Phase != check.Verified {
		t.Fatal("new slot's check was not confirmed", confirmed.Phase)
	}
}

// P6a pins: the connection-check read reports the current slot under the
// admission, reading the Store and then the owner's proof while it holds
// it. Every slot or Store refusal is the store-unavailable failure; a
// verification that gave no proof is reported as such. A refusal on the slot
// reads no Store.
func TestCurrentConnectionCheckReportsTheCurrentSlotOrRefuses(t *testing.T) {
	for _, verified := range []bool{false, true} {
		f := newCheckNativeFixture(t, verified)
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		before := f.observed()
		var got client.ConnectionCheckBinding
		err := f.admitted("current connection check", func(ctx context.Context) error {
			var err error
			got, err = f.s.CurrentConnectionCheck(ctx)
			return err
		})
		b := f.opened.Endpoint.Binding
		want := client.ConnectionCheckBinding{BuildID: b.BuildId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId,
			ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: "3", ChallengeDigest: *f.input.ChallengeSha256}
		if verified {
			want.ProofCurrent, want.ProofDigest, want.ProofWorkspaceID = true, f.proofDigest(), "work"
		}
		if err != nil || got != want || held != 1 || f.status.reads != 1 || f.observed() != before {
			t.Fatalf("verified=%v: %+v %v held=%d reads=%d, want %+v", verified, got, err, held, f.status.reads, want)
		}
	}
	f := newCheckNativeFixture(t, false)
	f.pend()
	if got, err := f.s.CurrentConnectionCheck(context.Background()); err != nil || !got.ProofUnconfirmed || got.ProofCurrent ||
		got.ProofDigest != "" || got.ChallengeDigest != *f.input.ChallengeSha256 {
		t.Fatalf("a verification without a proof: %+v %v", got, err)
	}
	for _, row := range []struct {
		name, want string
		reads      int
		prepare    func(*checkNativeFixture) func()
	}{
		{"no slot", "unavailable", 0, func(f *checkNativeFixture) func() { f.close(); return nil }},
		{"closing", "unavailable", 0, func(f *checkNativeFixture) func() { f.closeFails(); return nil }},
		{"startup uncertain", "unavailable", 0, func(f *checkNativeFixture) func() { f.uncertain(); return nil }},
		{"no challenge", "unavailable", 0, func(f *checkNativeFixture) func() {
			f.close()
			in := f.input
			in.ChallengeSha256 = nil
			connectorOpen(f.t, f.s, "reopen", in)
			return nil
		}},
		{"status failure", "unavailable", 1, func(f *checkNativeFixture) func() { f.status.err = errors.New("status"); return nil }},
		{"approval absent", "unavailable", 1, func(f *checkNativeFixture) func() { f.status.absent = true; return nil }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, false)
			restore := row.prepare(f)
			before := f.observed()
			got, err := f.s.CurrentConnectionCheck(context.Background())
			if restore != nil {
				restore()
			}
			if checkClass(err) != row.want || got != (client.ConnectionCheckBinding{}) || f.status.reads != row.reads || f.observed() != before {
				t.Fatalf("%+v %s reads=%d, want %s reads=%d", got, checkClass(err), f.status.reads, row.want, row.reads)
			}
		})
	}
}

// The check operations refuse a slot whose parts carry no owner, because it
// has no verification owner. The session tests pin those refusals ("no
// owner" in TestCurrentCheckObservesTheSlotThenTheStoreThenTheProofUnderTheAdmission,
// TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck and
// TestConfirmCheckReturnsTheCorrelationOfTheAcknowledgedCheck); this is the
// boot side of that rule.
func TestVerificationOwnerIsAbsentWithoutTheSlotOwner(t *testing.T) {
	s, _, _, _, _ := newConnectorFixture(t)
	if s.VerificationOwner(nil) != nil || s.VerificationOwner(&container.ConnectorParts{}) != nil {
		t.Fatal("a slot without an owner has a verification owner")
	}
}

const (
	checkParent      = "check-parent"
	checkOtherParent = "check-other-parent"
	checkID          = "11111111-1111-4111-8111-111111111111"
	checkOtherID     = "22222222-2222-4222-8222-222222222222"
)

// P6a pins: arming validates the request before the admission, then reads
// the Store under it before the slot. Every refusal leaves the slot's check
// state as it was; only a pending proof returns the owner's own failure. A
// Status arm replaces any earlier check with this one, unacknowledged and
// unsent; a Bootstrap arm clears the status expectation. Both bind the
// parent.
func TestArmOriginalStatusCheckRefusesOrReplacesTheSlotCheck(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(scope *connectorcheck.Scope, parent *string)
	}{
		{"invalid scope", func(scope *connectorcheck.Scope, _ *string) { scope.Model = "other" }},
		{"no document digest", func(scope *connectorcheck.Scope, _ *string) { scope.DocumentDigest = "" }},
		{"no parent", func(_ *connectorcheck.Scope, parent *string) { *parent = "" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope, parent := f.scope(connectorcheck.Status, checkID), checkParent
			row.prepare(&scope, &parent)
			before := f.observed()
			err := f.unadmitted(func(ctx context.Context) error { return f.s.ArmOriginalStatusCheck(ctx, parent, checkID, scope) })
			if checkClass(err) != "unavailable" || f.status.reads != 0 || f.observed() != before {
				t.Fatalf("%s reads=%d %s", checkClass(err), f.status.reads, f.observed())
			}
		})
	}
	hash := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	for _, row := range []struct {
		name     string
		verified bool
		mode     connectorcheck.Mode
		want     string
		reads    int
		prepare  func(f *checkNativeFixture, scope *connectorcheck.Scope, id *string)
	}{
		{"status failure", true, connectorcheck.Status, "unavailable", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.status.err = errors.New("status") }},
		{"approval absent", true, connectorcheck.Status, "unavailable", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.status.absent = true }},
		{"other computer generation", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ComputerGeneration = "4" }},
		{"no slot", true, connectorcheck.Status, "unavailable", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.close() }},
		{"closing", true, connectorcheck.Status, "unavailable", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.closeFails() }},
		{"startup uncertain", true, connectorcheck.Status, "unavailable", 1, func(f *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			f.uncertain()
			*scope = f.scope(connectorcheck.Status, checkID)
		}},
		{"argument check ID differs from the scope", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, _ *connectorcheck.Scope, id *string) { *id = checkOtherID }},
		{"other challenge", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.ChallengeDigest = hash("other")
		}},
		{"other build", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BuildID = hash("other") }},
		{"other backend generation", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other runtime", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other connector generation", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"status without proof", false, connectorcheck.Status, "unavailable", 1, func(*checkNativeFixture, *connectorcheck.Scope, *string) {}},
		{"other attachment", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.AttachmentDigest = hash("other")
		}},
		{"other workspace", true, connectorcheck.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.WorkspaceID = "other" }},
		{"pending proof", false, connectorcheck.Status, "authority COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED connector-owner", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.pend() }},
		{"bootstrap with proof", true, connectorcheck.Bootstrap, "unavailable", 1, func(*checkNativeFixture, *connectorcheck.Scope, *string) {}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, row.verified)
			id := checkID
			if row.mode == connectorcheck.Bootstrap {
				id = ""
			}
			scope := f.scope(row.mode, id)
			row.prepare(f, &scope, &id)
			before := f.observed()
			err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, id, scope)
			if checkClass(err) != row.want || f.status.reads != row.reads || f.observed() != before {
				t.Fatalf("%s reads=%d %s, want %s reads=%d", checkClass(err), f.status.reads, f.observed(), row.want, row.reads)
			}
		})
	}
	t.Run("same parent again", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		before := f.observed()
		err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkOtherID, f.scope(connectorcheck.Status, checkOtherID))
		if checkClass(err) != "unavailable" || f.observed() != before {
			t.Fatal(checkClass(err), f.observed())
		}
	})
	t.Run("status replaces an acknowledged sent check", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		f.armed(checkParent, checkID)
		if got := f.observed(); got != (checkObserved{status: checkParent, statusID: checkID}) {
			t.Fatal("prior state", got)
		}
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		err := f.admitted("arm", func(ctx context.Context) error {
			return f.s.ArmOriginalStatusCheck(ctx, checkOtherParent, checkOtherID, f.scope(connectorcheck.Status, checkOtherID))
		})
		// Only the new parent is bound and its check is not acknowledged, so
		// no confirmation is accepted; the slot expects exactly that check,
		// unsent, so its Send records once.
		if got := f.observed(); err != nil || held != 1 || got != (checkObserved{}) {
			t.Fatal(err, held, got)
		}
		if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, f.scope(connectorcheck.Status, checkID)); checkClass(err) != "unavailable" {
			t.Fatal("the replaced check is still armed", checkClass(err))
		}
		if err := f.s.RecordOriginalStatusSend(context.Background(), checkOtherParent, f.scope(connectorcheck.Status, checkOtherID)); err != nil {
			t.Fatal("the new check is not armed", err)
		}
	})
	// A Bootstrap arm needs a slot without a proof and a Status arm one with
	// a proof, so no host sequence reaches a Bootstrap arm over an
	// acknowledged sent Status check. The session test
	// TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck ("bootstrap clears
	// the expectation") pins that it clears one; here a Bootstrap arm binds
	// its parent and arms no status expectation.
	t.Run("bootstrap binds the parent without a status expectation", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", f.scope(connectorcheck.Bootstrap, "")); err != nil {
			t.Fatal(err)
		}
		if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, f.scope(connectorcheck.Status, checkID)); checkClass(err) != "unavailable" {
			t.Fatal("a Bootstrap arm expects a status check", checkClass(err))
		}
		err := f.admitted("arm", func(ctx context.Context) error {
			return f.s.ArmOriginalStatusCheck(ctx, checkOtherParent, "", f.scope(connectorcheck.Bootstrap, ""))
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, f.scope(connectorcheck.Bootstrap, "")); checkClass(err) != "unavailable" {
			t.Fatal("the replaced parent is still bound", checkClass(err))
		}
		if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkOtherParent, f.scope(connectorcheck.Bootstrap, "")); err != nil {
			t.Fatal("the new parent is not bound", err)
		}
	})
}

// P6a pins: recording a Send ignores a Bootstrap scope without the
// admission, validates a Status request before it, and under it records the
// Send of exactly the armed check of the bound parent and its armed scope.
// It reads no Store. The session test
// TestRecordCheckSendRefusesAScopeOtherThanTheArmedOne varies each scope
// field.
func TestRecordOriginalStatusSendRecordsOnlyTheArmedCheck(t *testing.T) {
	t.Run("before the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		before := f.observed()
		invalid := f.scope(connectorcheck.Status, checkID)
		invalid.Model = "other"
		for _, row := range []struct {
			name, parent, want string
			scope              connectorcheck.Scope
		}{
			{"bootstrap", "", "ok", connectorcheck.Scope{Mode: connectorcheck.Bootstrap}},
			{"invalid scope", checkParent, "unavailable", invalid},
			{"no parent", "", "unavailable", f.scope(connectorcheck.Status, checkID)},
		} {
			err := f.unadmitted(func(ctx context.Context) error { return f.s.RecordOriginalStatusSend(ctx, row.parent, row.scope) })
			if checkClass(err) != row.want || f.observed() != before {
				t.Fatal(row.name, checkClass(err), f.observed())
			}
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(f *checkNativeFixture, scope *connectorcheck.Scope, parent *string)
	}{
		{"no slot", func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.close() }},
		{"closing", func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.closeFails() }},
		{"other parent", func(_ *checkNativeFixture, _ *connectorcheck.Scope, parent *string) { *parent = checkOtherParent }},
		{"other check", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.CheckID = checkOtherID }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(connectorcheck.Status, checkID)
			if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, scope); err != nil {
				t.Fatal(err)
			}
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before, reads := f.observed(), f.status.reads
			err := f.s.RecordOriginalStatusSend(context.Background(), parent, scope)
			if checkClass(err) != "unavailable" || f.observed() != before || f.status.reads != reads {
				t.Fatal(checkClass(err), f.observed())
			}
		})
	}
	t.Run("records the send", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		scope := f.scope(connectorcheck.Status, checkID)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, scope); err != nil {
			t.Fatal(err)
		}
		reads := f.status.reads
		for range 2 {
			err := f.admitted("record", func(ctx context.Context) error { return f.s.RecordOriginalStatusSend(ctx, checkParent, scope) })
			if err != nil || f.status.reads != reads {
				t.Fatal(err, f.status.reads-reads)
			}
		}
		// The recorded Send lets an argument-free call on the slot's own
		// socket acknowledge exactly the armed check.
		out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding})
		if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != checkID {
			t.Fatal("the Send was not recorded for the armed check")
		}
	})
}

// P6a pins: confirming validates the scope before the admission, reads the
// Store under it, and returns the correlation digest of the parent, scope,
// check and current proof without changing the slot. Every refusal is the
// store-unavailable failure, a missing or pending proof included.
func TestConfirmOriginalConnectionCheckReturnsTheCorrelationDigest(t *testing.T) {
	t.Run("status", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		scope := f.scope(connectorcheck.Status, checkID)
		f.armed(checkParent, checkID)
		before := f.observed()
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		var digest string
		err := f.admitted("confirm", func(ctx context.Context) error {
			var err error
			digest, err = f.s.ConfirmOriginalConnectionCheck(ctx, checkParent, scope)
			return err
		})
		if err != nil || held != 1 || digest != checkCorrelation(checkParent, scope, f.proofDigest()) || f.observed() != before {
			t.Fatal(err, held, digest, f.observed())
		}
	})
	t.Run("bootstrap", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(connectorcheck.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		f.verify()
		before := f.observed()
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, scope)
		if err != nil || digest != checkCorrelation(checkParent, scope, f.proofDigest()) || f.observed() != before {
			t.Fatal(err, digest, f.observed())
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(scope *connectorcheck.Scope)
	}{
		{"invalid scope", func(scope *connectorcheck.Scope) { scope.Model = "other" }},
		{"no document digest", func(scope *connectorcheck.Scope) { scope.DocumentDigest = "" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(connectorcheck.Status, checkID)
			f.armed(checkParent, checkID)
			row.prepare(&scope)
			reads := f.status.reads
			var digest string
			err := f.unadmitted(func(ctx context.Context) error {
				var err error
				digest, err = f.s.ConfirmOriginalConnectionCheck(ctx, checkParent, scope)
				return err
			})
			if checkClass(err) != "unavailable" || digest != "" || f.status.reads != reads {
				t.Fatal(checkClass(err), digest, f.status.reads-reads)
			}
		})
	}
	hash := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	for _, row := range []struct {
		name    string
		reads   int
		prepare func(f *checkNativeFixture, scope *connectorcheck.Scope, parent *string)
	}{
		{"status failure", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.status.err = errors.New("status") }},
		{"approval absent", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.status.absent = true }},
		{"other computer generation", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ComputerGeneration = "4" }},
		{"no slot", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.close() }},
		{"closing", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.closeFails() }},
		{"startup uncertain", 1, func(f *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			f.uncertain()
			*scope = f.scope(connectorcheck.Status, checkID)
		}},
		{"other parent", 1, func(_ *checkNativeFixture, _ *connectorcheck.Scope, parent *string) { *parent = checkOtherParent }},
		{"other challenge", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.ChallengeDigest = hash("other")
		}},
		{"other build", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BuildID = hash("other") }},
		{"other backend generation", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other runtime", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other connector generation", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"other workspace", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.WorkspaceID = "other" }},
		{"other attachment", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.AttachmentDigest = hash("other")
		}},
		{"other check", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.CheckID = checkOtherID }},
		// B-CONFIRM-SCOPE: the confirmation names the exact armed scope.
		{"other scope digest", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ScopeDigest = hash("other") }},
		{"other tunnel", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.TunnelID = "other" }},
		{"other app", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.AppName = "other" }},
		{"other prompt", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.PromptDigest = hash("other")
		}},
		{"other document", 1, func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			scope.DocumentDigest = hash("other")
		}},
		{"bootstrap scope of the armed status check", 1, func(f *checkNativeFixture, scope *connectorcheck.Scope, _ *string) {
			*scope = f.scope(connectorcheck.Bootstrap, "")
		}},
		{"not acknowledged", 1, func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) {
			// The same check armed again is unacknowledged and unsent. Its
			// Store read is the fixture's own.
			reads := f.status.reads
			defer func() { f.status.reads = reads }()
			if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, f.scope(connectorcheck.Status, checkID)); err != nil {
				f.t.Fatal(err)
			}
			if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
				f.t.Fatal(err)
			}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(connectorcheck.Status, checkID)
			f.armed(checkParent, checkID)
			reads := f.status.reads
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before := f.observed()
			digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), parent, scope)
			if checkClass(err) != "unavailable" || digest != "" || f.status.reads-reads != row.reads || f.observed() != before {
				t.Fatal(checkClass(err), digest, f.status.reads-reads, f.observed())
			}
		})
	}
	// B-CONFIRM-SCOPE: a Bootstrap confirmation of an armed Status check
	// whose Send is neither recorded nor acknowledged names the same parent,
	// endpoint, workspace and challenge, and is still refused.
	t.Run("bootstrap scope before acknowledgement", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		before := f.observed()
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, f.scope(connectorcheck.Bootstrap, ""))
		if checkClass(err) != "unavailable" || digest != "" || f.observed() != before {
			t.Fatal("a Bootstrap confirmation of an armed Status check", checkClass(err), digest, f.observed())
		}
	})
	t.Run("no proof", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(connectorcheck.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, scope)
		if checkClass(err) != "unavailable" || digest != "" {
			t.Fatal(checkClass(err), digest)
		}
	})
	t.Run("pending proof", func(t *testing.T) {
		// The armed Bootstrap scope passes the slot check, so the pending
		// proof is what refuses.
		f := newCheckNativeFixture(t, false)
		scope := f.scope(connectorcheck.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		f.pend()
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, scope)
		if checkClass(err) != "unavailable" || digest != "" {
			t.Fatal(checkClass(err), digest)
		}
	})
}

// P6a pins: retiring takes the admission before it looks at the request,
// reads no Store, and clears the slot's check when the parent, runtime,
// backend generation and status check match. It retires a closing or
// uncertain slot too and does not compare the build or connector
// generation.
func TestRetireOriginalConnectionCheckClearsOnlyTheMatchingCheck(t *testing.T) {
	// Retiring clears the check, so the same Retire is refused again.
	retiredAgain := func(f *checkNativeFixture, parent string, scope connectorcheck.Scope) bool {
		return checkClass(f.s.RetireOriginalConnectionCheck(context.Background(), parent, scope)) == "unavailable"
	}
	t.Run("an empty request waits for the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		f.armed(checkParent, checkID)
		before := f.observed()
		err := f.admitted("retire", func(ctx context.Context) error {
			return f.s.RetireOriginalConnectionCheck(ctx, "", connectorcheck.Scope{})
		})
		if checkClass(err) != "unavailable" || f.observed() != before {
			t.Fatal(checkClass(err), f.observed())
		}
	})
	for _, row := range []struct {
		name, want string
		prepare    func(f *checkNativeFixture, scope *connectorcheck.Scope, parent *string)
	}{
		{"no slot", "unavailable", func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.close() }},
		{"other parent", "unavailable", func(_ *checkNativeFixture, _ *connectorcheck.Scope, parent *string) { *parent = checkOtherParent }},
		{"other runtime", "unavailable", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other backend generation", "unavailable", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other check", "unavailable", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.CheckID = checkOtherID }},
		{"other build", "ok", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.BuildID = "other" }},
		{"other connector generation", "ok", func(_ *checkNativeFixture, scope *connectorcheck.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"closing", "ok", func(f *checkNativeFixture, _ *connectorcheck.Scope, _ *string) { f.closeFails() }},
		// No host sequence arms a check on a startup-uncertain slot: the
		// session test TestRetireCheckClearsTheMatchingCheckEvenOfAClosingSlot
		// ("startup uncertain") pins that Retire still clears one.
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(connectorcheck.Status, checkID)
			f.armed(checkParent, checkID)
			reads := f.status.reads
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before := f.observed()
			err := f.s.RetireOriginalConnectionCheck(context.Background(), parent, scope)
			want := before
			if row.want == "ok" {
				want = checkObserved{}
			}
			if checkClass(err) != row.want || f.observed() != want || f.status.reads != reads {
				t.Fatal(checkClass(err), f.observed())
			}
			if row.want == "ok" && !retiredAgain(f, parent, scope) {
				t.Fatal("the retired check is still armed")
			}
		})
	}
	t.Run("bootstrap", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(connectorcheck.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, scope); err != nil || !retiredAgain(f, checkParent, scope) {
			t.Fatal(err)
		}
	})
}

// NF-1512-SCOPE for the connection-check entry points: after Close and an
// Open of another runtime, requests that name the closed slot's check are
// refused and leave the new slot's armed check as it was.
func TestConnectionCheckRequestsForAClosedSlotAreRefusedAfterReopen(t *testing.T) {
	f := newCheckNativeFixture(t, true)
	old := f.scope(connectorcheck.Status, checkID)
	f.armed(checkParent, checkID)
	f.close()
	in := f.input
	in.RuntimeId = "runtime-b"
	opened := connectorOpen(t, f.s, "reopen", in)
	f.opened = opened
	f.verify()
	if err := f.s.ArmOriginalStatusCheck(context.Background(), checkOtherParent, checkOtherID, f.scope(connectorcheck.Status, checkOtherID)); err != nil {
		t.Fatal(err)
	}
	before := f.observed()
	if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, old); checkClass(err) != "unavailable" {
		t.Fatal("arm", checkClass(err))
	}
	if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, old); checkClass(err) != "unavailable" {
		t.Fatal("record", checkClass(err))
	}
	if digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, old); checkClass(err) != "unavailable" || digest != "" {
		t.Fatal("confirm", checkClass(err), digest)
	}
	if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, old); checkClass(err) != "unavailable" {
		t.Fatal("retire", checkClass(err))
	}
	if f.observed() != before {
		t.Fatal("a closed slot's request changed the new slot", f.observed())
	}
}

// B-RECORD-SCOPE: after Close and an Open of another runtime whose slot is
// armed with the same parent and check ID, a Send record that names the
// closed slot's scope is refused and records nothing, so an argument-free
// status call on the new slot's socket acknowledges nothing. The new slot's
// own Send record still succeeds.
func TestRecordOriginalStatusSendNamingAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	f := newCheckNativeFixture(t, true)
	old := f.scope(connectorcheck.Status, checkID)
	f.armed(checkParent, checkID)
	f.close()
	in := f.input
	in.RuntimeId = "runtime-b"
	f.opened = connectorOpen(t, f.s, "reopen", in)
	f.verify()
	current := f.scope(connectorcheck.Status, checkID)
	if current.RuntimeID == old.RuntimeID {
		t.Fatal("the reopened slot kept the closed slot's runtime")
	}
	if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, current); err != nil {
		t.Fatal(err)
	}
	before := f.observed()
	if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, old); checkClass(err) != "unavailable" || f.observed() != before {
		t.Fatal("a Send record naming the closed slot's scope was accepted", checkClass(err), f.observed())
	}
	out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding})
	if state := verificationState(t, out, err); state.CheckId != nil || f.acknowledged(checkID) {
		t.Fatal("an argument-free status call acknowledged the check after a refused Send record")
	}
	if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, current); err != nil {
		t.Fatal("the new slot's own Send record", checkClass(err))
	}
	out, err = verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding})
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != checkID {
		t.Fatal("the new slot's own Send was not recorded")
	}
}

// P6a pin: only a durably published VERIFIED retires the slot's check. The
// slot is still armed when VERIFIED is published, and a failed publication
// leaves it armed.
func TestASettlementRetiresTheSlotCheckOnlyAfterVerifiedIsPublished(t *testing.T) {
	for _, fail := range []bool{false, true} {
		f := newCheckNativeFixture(t, true)
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(base, "farol-state", "go-core", "computer")
		if err = os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		store, err := accessrepo.Create(root, accessrepo.Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}, f.journal.clock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		probe := &verifiedProbeStore{Store: store}
		owner, timers := heldCheck(t, probe, f.s, statusReady(t))
		ctx := context.Background()
		id := "0311add3-b03c-4f89-b916-aea6a0a39245"
		if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
			t.Fatal("claim", first, err)
		}
		current, err := f.s.CurrentConnectionCheck(ctx)
		if err != nil {
			t.Fatal(err)
		}
		prepared, _, err := owner.Prepare(ctx, id, client.ConnectionCheckSelection{
			Mode: connectorcheck.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
			WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
			ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
		})
		if err != nil || prepared.Scope == nil {
			t.Fatal("prepare", err)
		}
		if _, err = owner.Arm(ctx, id); err != nil {
			t.Fatal("arm", err)
		}
		checkID := prepared.Scope.CheckID
		out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &checkID})
		if state := verificationState(t, out, err); state.CheckId == nil {
			t.Fatal("the socket did not acknowledge the check")
		}
		// The slot still holds the owner's acknowledged check while the
		// owner's own confirmation succeeds; Retire clears it.
		confirmable := func() bool {
			_, err := f.s.ConfirmOriginalConnectionCheck(ctx, id, *prepared.Scope)
			return err == nil
		}
		if !confirmable() {
			t.Fatal("the acknowledged check is not confirmable")
		}
		atPublication := false
		probe.onVerified = func() { atPublication = confirmable() }
		if fail {
			probe.err = errors.New("verified publication failed")
		}
		settled := ended(t, owner, id, timers.tick)
		if !atPublication {
			t.Fatal("the check was retired before VERIFIED was published")
		}
		if fail && (settled.Phase == check.Verified || !confirmable()) || !fail && (settled.Phase != check.Verified || confirmable()) {
			t.Fatal(fail, settled.Phase)
		}
	}
}
