package boot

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

	wire "github.com/legrch/farol/gen/desktop/v1"
	connectorsvc "github.com/legrch/farol/modules/computer/app/services/connector"
	checkadapter "github.com/legrch/farol/modules/computer/desktop/check"
	check "github.com/legrch/farol/modules/computer/domain/connector"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/transport/desktop"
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
	out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{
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
	owner := connectorsvc.NewConnectionCheckOwner(store, s, connectorsvc.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	id := "0311add3-b03c-4f89-b916-aea6a0a39242"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	prepared, prompt, err := owner.Prepare(ctx, id, connectorsvc.ConnectionCheckSelection{
		Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	})
	if err != nil || prepared.Scope == nil || prepared.Scope.CheckID == "" ||
		strings.Contains(prompt, prepared.Scope.CheckID) ||
		!strings.Contains(prompt, "with no arguments") {
		t.Fatal("original Go prompt/nonce", err)
	}
	if owner.ReceiptAvailable(ctx, id) || s.slotNow().ExpectedStatusCheckID() != "" {
		t.Fatal("saved attachment or preparation counted as fresh evidence")
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("durable dispatch arm", err)
	}
	query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding, CheckId: &prepared.Scope.CheckID}
	out, err = verificationInvoke(t, s.verificationObservationMethod(), query)
	if host := verificationState(t, out, err); host.CheckId != nil || owner.ReceiptAvailable(ctx, id) {
		t.Fatal("host observation acknowledged a provider call")
	}
	wrong := "49a0cb44-5c67-4aae-9b56-41db024507d3"
	wrongQuery := query
	wrongQuery.CheckId = &wrong
	out, err = verificationInvoke(t, s.verificationObservationMethodFor(s.slotNow()), wrongQuery)
	if state := verificationState(t, out, err); state.CheckId != nil || owner.ReceiptAvailable(ctx, id) {
		t.Fatal("wrong provider ID accepted")
	}
	if _, err = owner.Confirm(ctx, id); err == nil {
		t.Fatal("uncorrelated receipt confirmed")
	}
	// ChatGPT's cached schema sends {}: a public call acknowledges once this
	// check's own Send was durably recorded.
	if _, err = owner.RetainSend(ctx, id, true); err != nil {
		t.Fatal("send acknowledgement", err)
	}
	passive := query
	passive.CheckId = nil
	out, err = verificationInvoke(t, s.verificationObservationMethodFor(s.slotNow()), passive)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !owner.ReceiptAvailable(ctx, id) {
		t.Fatal("argument-free provider call was not observed")
	}
	confirmed, err := owner.Confirm(ctx, id)
	if err != nil || confirmed.Phase != check.Verified || confirmed.Receipt == nil || confirmed.Receipt.CheckID != prepared.Scope.CheckID {
		t.Fatal("original receipt not confirmed", err)
	}
	if native.calls != 1 {
		t.Fatal("status repeated native verification", native.calls)
	}
	if _, err = owner.Arm(ctx, id); err == nil {
		t.Fatal("verified operation authorized another Send")
	}
	// The owner may repeat the check as often as they like.
	again := "7f1d2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b"
	selection := connectorsvc.ConnectionCheckSelection{
		Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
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
		// The previous attempt ended unknown without confirming; the slot is
		// re-armed for the new check instead of staying locked.
		if _, err = owner.Arm(ctx, next); err != nil {
			t.Fatal("repeated check arm", i, err)
		}
		if _, err = owner.RetainSend(ctx, next, false); err != nil {
			t.Fatal("unknown outcome", i, err)
		}
	}
}

// Uses the existing Root/endpoint fixture. Not an actual external MCP witness.
func TestConnectorSocketRegistersBoundReadOnlyVerificationObservation(t *testing.T) {
	s, _, native, endpoint, input := newConnectorFixture(t)
	digest := sha256.Sum256([]byte("visible-challenge"))
	value := hex.EncodeToString(digest[:])
	input.ChallengeSha256 = &value
	opened, err := s.Open(context.Background(), "open", input)
	if err != nil {
		t.Fatal(err)
	}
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
	out, err = verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "initial-proof"})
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
	// Model the original Go owner arming a fresh status check on this slot.
	checkID := "fresh-status-check"
	s.sessionFixture().SetStatusCheck(checkID, s.slotNow().StatusCheckID())
	checkedQuery := query
	checkedQuery.CheckId = &checkID
	out, err = verificationInvoke(t, s.verificationObservationMethod(), checkedQuery)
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
	if checked.CheckId == nil || *checked.CheckId != checkID || *checked.Receipt != *proof.Receipt || native.calls != 1 {
		t.Fatal("matching socket check failed or changed retained proof")
	}
	out, err = verificationInvoke(t, s.verificationObservationMethod(), checkedQuery)
	observed := verificationState(t, out, err)
	if observed.CheckId == nil || *observed.CheckId != checkID {
		t.Fatal("desktop failed to observe matching acknowledgement")
	}
	otherID := "independent-status-check"
	otherQuery := query
	otherQuery.CheckId = &otherID
	out, err = verificationInvoke(t, method, otherQuery)
	independent := verificationState(t, out, err)
	if independent.CheckId != nil {
		t.Fatal("unarmed nonce was acknowledged")
	}
	// Simulate retirement of the old original and a fresh original slot owner.
	s.sessionFixture().SetStatusCheck(otherID, "")
	out, err = verificationInvoke(t, method, checkedQuery)
	late := verificationState(t, out, err)
	if late.CheckId != nil {
		t.Fatal("late prior nonce acknowledged the newer check")
	}
	out, err = verificationInvoke(t, method, otherQuery)
	_ = verificationState(t, out, err)
	out, err = verificationInvoke(t, s.verificationObservationMethod(), otherQuery)
	observed = verificationState(t, out, err)
	if observed.CheckId == nil || *observed.CheckId != otherID || native.calls != 1 {
		t.Fatal("current original acknowledgement missing")
	}
	// Even a matching public binding cannot transfer an old endpoint's method
	// to another retained slot. This is a synthetic slot-identity regression.
	original := s.sessionFixture().ReplaceCurrent(s.sessionFixture().CopyCurrent())
	out, err = verificationInvoke(t, method, query)
	s.sessionFixture().ReplaceCurrent(original)
	if err == nil && out != nil && out.Status == "ok" {
		t.Fatal("old socket observed a different retained slot")
	}
	if native.calls != 1 {
		t.Fatal("refused status performed native List")
	}
}

func TestConnectorSocketObservationRechecksCurrentAuthority(t *testing.T) {
	for _, mode := range []string{"revoked", "host-withdrawn", "expired", "startup-unknown", "closing", "crossed-binding", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, native, endpoint, input := newConnectorFixture(t)
			opened, err := s.Open(context.Background(), "open", input)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Shutdown() })
			query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
			ctx := context.Background()
			switch mode {
			case "revoked":
				journal.RevokeParticipant(opened.Execution.ParticipantId)
			case "host-withdrawn":
				_, _ = s.root.guard.deactivate()
			case "expired":
				journal.clock.now = journal.clock.now.Add(24 * time.Hour)
			case "startup-unknown":
				s.sessionFixture().MarkStartupUncertain()
			case "closing":
				s.sessionFixture().MarkClosing(true)
			case "crossed-binding":
				query.Binding.RuntimeId = "foreign"
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			raw, _ := json.Marshal(query)
			out, err := endpoint.methods["computer.connector.verification"].Handle(ctx, desktop.Request{RequestID: "observe", Body: raw})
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
	out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{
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
	owner := connectorsvc.NewConnectionCheckOwner(store, s, connectorsvc.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	selection := connectorsvc.ConnectionCheckSelection{
		Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	}
	socket := s.verificationObservationMethodFor(s.slotNow())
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
	if _, err = owner.RetainSend(ctx, earlier, true); err != nil {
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
	if state := verificationState(t, out, err); state.CheckId != nil || owner.ReceiptAvailable(ctx, later) {
		t.Fatal("an argument-free call before this check's Send acknowledged it")
	}
	if _, err = owner.Confirm(ctx, later); err == nil {
		t.Fatal("a call before Send confirmed the newer check")
	}
	if _, err = owner.RetainSend(ctx, later, true); err != nil {
		t.Fatal("later send", err)
	}
	// A wrong explicit ID still never acknowledges, even after Send.
	out, err = verificationInvoke(t, socket, otherWrongQuery(argumentFree))
	if state := verificationState(t, out, err); state.CheckId != nil || owner.ReceiptAvailable(ctx, later) {
		t.Fatal("wrong provider ID accepted after Send")
	}
	// The trusted host observation can never acknowledge, with or without ID.
	hostQuery := argumentFree
	hostQuery.CheckId = &prepared.Scope.CheckID
	for _, q := range []wire.ComputerConnectorVerificationQuery{argumentFree, hostQuery} {
		out, err = verificationInvoke(t, s.verificationObservationMethod(), q)
		if state := verificationState(t, out, err); state.CheckId != nil || owner.ReceiptAvailable(ctx, later) {
			t.Fatal("host observation acknowledged the check")
		}
	}
	out, err = verificationInvoke(t, socket, argumentFree)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !owner.ReceiptAvailable(ctx, later) {
		t.Fatal("argument-free call after this check's Send was not observed")
	}
	confirmed, err := owner.Confirm(ctx, later)
	if err != nil || confirmed.Phase != check.Verified || confirmed.Receipt == nil || confirmed.Receipt.CheckID != prepared.Scope.CheckID {
		t.Fatal("newer check was not confirmed", err)
	}
	if prior, _, _ := store.CheckStatus(ctx, earlier); prior.Phase != check.OutcomeUnknown {
		t.Fatal("superseded attempt changed", prior.Phase)
	}
}

// A durably recorded Send whose acknowledgement window cannot be opened in
// the connector slot (here: the slot is closing) ends the check unknown at
// once, with a classified reason, instead of silently timing out later.
func TestUnrecordedStatusSendEndsTheCheckUnknownWithAReason(t *testing.T) {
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
	out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{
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
	owner := connectorsvc.NewConnectionCheckOwner(store, s, connectorsvc.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("existing proof", err)
	}
	id := "0311add3-b03c-4f89-b916-aea6a0a39242"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	if _, _, err = owner.Prepare(ctx, id, connectorsvc.ConnectionCheckSelection{
		Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	}); err != nil {
		t.Fatal("prepare", err)
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("arm", err)
	}
	s.sessionFixture().MarkClosing(true)
	// The explicit host-pipe advance carries the recorded Send to the real owner
	// and maps its classified failure to the outcome the caller sees. The
	// recorder keeps the owner's own error, so one Send proves both the
	// classification and the outcome.
	recorder := &retainSendRecorder{ConnectionCheckOwner: owner}
	outcome, err := checkadapter.New(recorder).Methods()["computer.check.advance"].Handle(ctx, desktop.Request{
		OperationID: "0311add3-b03c-4f89-b916-aea6a0a39243",
		Body:        []byte(`{"operationId":"` + id + `","stage":"sent"}`),
	})
	s.sessionFixture().MarkClosing(false)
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
	out, err = verificationInvoke(t, s.verificationObservationMethodFor(s.slotNow()), wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding})
	if state := verificationState(t, out, err); state.CheckId != nil {
		t.Fatal("an argument-free call acknowledged a check whose Send was not recorded")
	}
	if _, err = owner.Confirm(ctx, id); err == nil {
		t.Fatal("an unknown check was confirmed")
	}
}

// retainSendRecorder keeps the real owner's RetainSend error for assertion.
type retainSendRecorder struct {
	*connectorsvc.ConnectionCheckOwner
	err error
}

func (r *retainSendRecorder) RetainSend(ctx context.Context, id string, knownSend bool) (check.Entry, error) {
	e, err := r.ConnectionCheckOwner.RetainSend(ctx, id, knownSend)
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
	first, err := s.Open(context.Background(), "open", input)
	if err != nil {
		t.Fatal(err)
	}
	oldSocket := endpoint.methods["computer.connector.verification"]
	if _, err = s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: first.Endpoint.Binding}); err != nil {
		t.Fatal(err)
	}
	opened, err := s.Open(context.Background(), "reopen", input)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	newSocket := endpoint.methods["computer.connector.verification"]
	ctx := context.Background()
	out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{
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
	owner := connectorsvc.NewConnectionCheckOwner(store, s, connectorsvc.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
	current, err := s.CurrentConnectionCheck(ctx)
	if err != nil || !current.ProofCurrent {
		t.Fatal("reopened proof", err)
	}
	id := "0311add3-b03c-4f89-b916-aea6a0a39244"
	if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
		t.Fatal("claim", first, err)
	}
	prepared, _, err := owner.Prepare(ctx, id, connectorsvc.ConnectionCheckSelection{
		Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
		WorkspaceID: "work", ChallengeDigest: current.ChallengeDigest,
		ComputerGeneration: current.ComputerGeneration, DocumentDigest: strings.Repeat("d", 64),
	})
	if err != nil || prepared.Scope == nil || prepared.Scope.CheckID == "" {
		t.Fatal("prepare", err)
	}
	if _, err = owner.Arm(ctx, id); err != nil {
		t.Fatal("arm", err)
	}
	if _, err = owner.RetainSend(ctx, id, true); err != nil {
		t.Fatal("send", err)
	}
	argumentFree := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	exact := argumentFree
	exact.CheckId = &prepared.Scope.CheckID
	for _, q := range []wire.ComputerConnectorVerificationQuery{argumentFree, exact} {
		out, err = verificationInvoke(t, oldSocket, q)
		if err == nil && out != nil && out.Status == "ok" || owner.ReceiptAvailable(ctx, id) {
			t.Fatal("the closed slot's socket observed or acknowledged the new slot", out, err)
		}
	}
	if _, err = owner.Confirm(ctx, id); err == nil {
		t.Fatal("an old socket callback confirmed the new slot's check")
	}
	out, err = verificationInvoke(t, newSocket, argumentFree)
	if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != prepared.Scope.CheckID || !owner.ReceiptAvailable(ctx, id) {
		t.Fatal("the new slot's own socket was not observed")
	}
	if confirmed, err := owner.Confirm(ctx, id); err != nil || confirmed.Phase != check.Verified {
		t.Fatal("new slot's check was not confirmed", err)
	}
}
