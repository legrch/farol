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
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], query)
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
	if checked.CheckId == nil || *checked.CheckId != checkID || *checked.Receipt != *proof.Receipt || native.calls != 1 {
		t.Fatal("matching socket check failed or changed retained proof")
	}
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], checkedQuery)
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
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], otherQuery)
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
		out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], q)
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

// P6a pins: the connection-check read reports the current slot under the
// admission, reading the Store and then the owner's proof while it holds
// it. Every slot or Store refusal is the store-unavailable failure; a
// pending proof returns the owner's own failure unchanged. A refusal on the
// slot reads no Store.
func TestCurrentConnectionCheckReportsTheCurrentSlotOrRefuses(t *testing.T) {
	for _, verified := range []bool{false, true} {
		f := newCheckNativeFixture(t, verified)
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		before := f.state()
		var got connectorsvc.ConnectionCheckBinding
		err := f.admitted("current connection check", func(ctx context.Context) error {
			var err error
			got, err = f.s.CurrentConnectionCheck(ctx)
			return err
		})
		b := f.opened.Endpoint.Binding
		want := connectorsvc.ConnectionCheckBinding{BuildID: b.BuildId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId,
			ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: "3", ChallengeDigest: *f.input.ChallengeSha256}
		if verified {
			want.ProofCurrent, want.ProofDigest, want.ProofWorkspaceID = true, f.proofDigest(), "work"
		}
		if err != nil || got != want || held != 1 || f.status.reads != 1 || f.state() != before {
			t.Fatalf("verified=%v: %+v %v held=%d reads=%d, want %+v", verified, got, err, held, f.status.reads, want)
		}
	}
	for _, row := range []struct {
		name, want string
		reads      int
		prepare    func(*checkNativeFixture) func()
	}{
		{"no slot", "unavailable", 0, func(f *checkNativeFixture) func() { f.close(); return nil }},
		{"closing", "unavailable", 0, func(f *checkNativeFixture) func() {
			f.s.sessionFixture().MarkClosing(true)
			return func() { f.s.sessionFixture().MarkClosing(false) }
		}},
		{"startup uncertain", "unavailable", 0, func(f *checkNativeFixture) func() { f.s.sessionFixture().MarkStartupUncertain(); return nil }},
		{"no owner", "unavailable", 0, func(f *checkNativeFixture) func() {
			parts := f.s.slotNow().Attachment()
			owner := parts.owner
			parts.owner = nil
			return func() { parts.owner = owner }
		}},
		{"no challenge", "unavailable", 0, func(f *checkNativeFixture) func() {
			f.close()
			in := f.input
			in.ChallengeSha256 = nil
			if _, err := f.s.Open(context.Background(), "reopen", in); err != nil {
				f.t.Fatal(err)
			}
			return nil
		}},
		{"status failure", "unavailable", 1, func(f *checkNativeFixture) func() { f.status.err = errors.New("status"); return nil }},
		{"approval absent", "unavailable", 1, func(f *checkNativeFixture) func() { f.status.absent = true; return nil }},
		{"pending proof", "authority COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED connector-owner", 1, func(f *checkNativeFixture) func() { f.pend(); return nil }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, false)
			restore := row.prepare(f)
			before := f.state()
			got, err := f.s.CurrentConnectionCheck(context.Background())
			if restore != nil {
				restore()
			}
			if checkClass(err) != row.want || got != (connectorsvc.ConnectionCheckBinding{}) || f.status.reads != row.reads || f.state() != before {
				t.Fatalf("%+v %s reads=%d, want %s reads=%d", got, checkClass(err), f.status.reads, row.want, row.reads)
			}
		})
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
		prepare func(scope *check.Scope, parent *string)
	}{
		{"invalid scope", func(scope *check.Scope, _ *string) { scope.Model = "other" }},
		{"no document digest", func(scope *check.Scope, _ *string) { scope.DocumentDigest = "" }},
		{"no parent", func(_ *check.Scope, parent *string) { *parent = "" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope, parent := f.scope(check.Status, checkID), checkParent
			row.prepare(&scope, &parent)
			before := f.state()
			err := f.unadmitted(func(ctx context.Context) error { return f.s.ArmOriginalStatusCheck(ctx, parent, checkID, scope) })
			if checkClass(err) != "unavailable" || f.status.reads != 0 || f.state() != before {
				t.Fatalf("%s reads=%d %s", checkClass(err), f.status.reads, f.state())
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
		mode     check.Mode
		want     string
		reads    int
		prepare  func(f *checkNativeFixture, scope *check.Scope, id *string)
	}{
		{"status failure", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.status.err = errors.New("status") }},
		{"approval absent", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.status.absent = true }},
		{"other computer generation", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ComputerGeneration = "4" }},
		{"no slot", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.close() }},
		{"closing", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			f.s.sessionFixture().MarkClosing(true)
			f.t.Cleanup(func() { f.s.sessionFixture().MarkClosing(false) })
		}},
		{"startup uncertain", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.s.sessionFixture().MarkStartupUncertain() }},
		{"no owner", true, check.Status, "unavailable", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			parts := f.s.slotNow().Attachment()
			owner := parts.owner
			parts.owner = nil
			f.t.Cleanup(func() { parts.owner = owner })
		}},
		{"argument check ID differs from the scope", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, _ *check.Scope, id *string) { *id = checkOtherID }},
		{"other challenge", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ChallengeDigest = hash("other") }},
		{"other build", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BuildID = hash("other") }},
		{"other backend generation", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other runtime", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other connector generation", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"status without proof", false, check.Status, "unavailable", 1, func(*checkNativeFixture, *check.Scope, *string) {}},
		{"other attachment", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.AttachmentDigest = hash("other") }},
		{"other workspace", true, check.Status, "unavailable", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.WorkspaceID = "other" }},
		{"pending proof", false, check.Status, "authority COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED connector-owner", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.pend() }},
		{"bootstrap with proof", true, check.Bootstrap, "unavailable", 1, func(*checkNativeFixture, *check.Scope, *string) {}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, row.verified)
			id := checkID
			if row.mode == check.Bootstrap {
				id = ""
			}
			scope := f.scope(row.mode, id)
			row.prepare(f, &scope, &id)
			before := f.state()
			err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, id, scope)
			if checkClass(err) != row.want || f.status.reads != row.reads || f.state() != before {
				t.Fatalf("%s reads=%d %s, want %s reads=%d", checkClass(err), f.status.reads, f.state(), row.want, row.reads)
			}
		})
	}
	t.Run("same parent again", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(check.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		before := f.state()
		err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkOtherID, f.scope(check.Status, checkOtherID))
		if checkClass(err) != "unavailable" || f.state() != before {
			t.Fatal(checkClass(err), f.state())
		}
	})
	t.Run("status replaces an acknowledged sent check", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		f.armed(checkParent, checkID)
		if got := f.state(); got != `parent="check-parent" expected="11111111-1111-4111-8111-111111111111" ack="11111111-1111-4111-8111-111111111111" send=true` {
			t.Fatal("prior state", got)
		}
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		err := f.admitted("arm", func(ctx context.Context) error {
			return f.s.ArmOriginalStatusCheck(ctx, checkOtherParent, checkOtherID, f.scope(check.Status, checkOtherID))
		})
		if got := f.state(); err != nil || held != 1 || got != `parent="check-other-parent" expected="22222222-2222-4222-8222-222222222222" ack="" send=false` {
			t.Fatal(err, held, got)
		}
	})
	t.Run("bootstrap clears an acknowledged sent check", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", f.scope(check.Bootstrap, "")); err != nil {
			t.Fatal(err)
		}
		if got := f.state(); got != `parent="check-parent" expected="" ack="" send=false` {
			t.Fatal("bootstrap arm", got)
		}
		f.s.sessionFixture().SetStatusCheck(checkID, checkID)
		if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, f.scope(check.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		err := f.admitted("arm", func(ctx context.Context) error {
			return f.s.ArmOriginalStatusCheck(ctx, checkOtherParent, "", f.scope(check.Bootstrap, ""))
		})
		if got := f.state(); err != nil || got != `parent="check-other-parent" expected="" ack="" send=false` {
			t.Fatal(err, got)
		}
	})
}

// P6a pins: recording a Send ignores a Bootstrap scope without the
// admission, validates a Status request before it, and under it records the
// Send of exactly the armed check of the bound parent. It reads no Store and
// does not compare the scope's binding with the slot.
func TestRecordOriginalStatusSendRecordsOnlyTheArmedCheck(t *testing.T) {
	t.Run("before the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(check.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		before := f.state()
		invalid := f.scope(check.Status, checkID)
		invalid.Model = "other"
		for _, row := range []struct {
			name, parent, want string
			scope              check.Scope
		}{
			{"bootstrap", "", "ok", check.Scope{Mode: check.Bootstrap}},
			{"invalid scope", checkParent, "unavailable", invalid},
			{"no parent", "", "unavailable", f.scope(check.Status, checkID)},
		} {
			err := f.unadmitted(func(ctx context.Context) error { return f.s.RecordOriginalStatusSend(ctx, row.parent, row.scope) })
			if checkClass(err) != row.want || f.state() != before {
				t.Fatal(row.name, checkClass(err), f.state())
			}
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(f *checkNativeFixture, scope *check.Scope, parent *string)
	}{
		{"no slot", func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.close() }},
		{"closing", func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			f.s.sessionFixture().MarkClosing(true)
			f.t.Cleanup(func() { f.s.sessionFixture().MarkClosing(false) })
		}},
		{"startup uncertain", func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.s.sessionFixture().MarkStartupUncertain() }},
		{"other parent", func(_ *checkNativeFixture, _ *check.Scope, parent *string) { *parent = checkOtherParent }},
		{"other check", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.CheckID = checkOtherID }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(check.Status, checkID)
			if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, scope); err != nil {
				t.Fatal(err)
			}
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before, reads := f.state(), f.status.reads
			err := f.s.RecordOriginalStatusSend(context.Background(), parent, scope)
			if checkClass(err) != "unavailable" || f.state() != before || f.status.reads != reads {
				t.Fatal(checkClass(err), f.state())
			}
		})
	}
	t.Run("records the send", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		scope := f.scope(check.Status, checkID)
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, scope); err != nil {
			t.Fatal(err)
		}
		reads := f.status.reads
		// The scope's binding is not compared with the slot's today.
		scope.RuntimeID = "other"
		for range 2 {
			err := f.admitted("record", func(ctx context.Context) error { return f.s.RecordOriginalStatusSend(ctx, checkParent, scope) })
			if got := f.state(); err != nil || f.status.reads != reads ||
				got != `parent="check-parent" expected="11111111-1111-4111-8111-111111111111" ack="" send=true` {
				t.Fatal(err, got)
			}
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
		scope := f.scope(check.Status, checkID)
		f.armed(checkParent, checkID)
		before := f.state()
		held := -1
		f.status.onStatus = func() { held = connectorAdmissionHeld(f.s) }
		var digest string
		err := f.admitted("confirm", func(ctx context.Context) error {
			var err error
			digest, err = f.s.ConfirmOriginalConnectionCheck(ctx, checkParent, scope)
			return err
		})
		if err != nil || held != 1 || digest != checkCorrelation(checkParent, scope, f.proofDigest()) || f.state() != before {
			t.Fatal(err, held, digest, f.state())
		}
	})
	t.Run("bootstrap", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(check.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		f.verify()
		before := f.state()
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, scope)
		if err != nil || digest != checkCorrelation(checkParent, scope, f.proofDigest()) || f.state() != before {
			t.Fatal(err, digest, f.state())
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(scope *check.Scope)
	}{
		{"invalid scope", func(scope *check.Scope) { scope.Model = "other" }},
		{"no document digest", func(scope *check.Scope) { scope.DocumentDigest = "" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(check.Status, checkID)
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
		prepare func(f *checkNativeFixture, scope *check.Scope, parent *string)
	}{
		{"status failure", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.status.err = errors.New("status") }},
		{"approval absent", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.status.absent = true }},
		{"other computer generation", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ComputerGeneration = "4" }},
		{"no slot", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.close() }},
		{"closing", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			f.s.sessionFixture().MarkClosing(true)
			f.t.Cleanup(func() { f.s.sessionFixture().MarkClosing(false) })
		}},
		{"startup uncertain", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.s.sessionFixture().MarkStartupUncertain() }},
		{"other parent", 1, func(_ *checkNativeFixture, _ *check.Scope, parent *string) { *parent = checkOtherParent }},
		{"other challenge", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ChallengeDigest = hash("other") }},
		{"other build", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BuildID = hash("other") }},
		{"other backend generation", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other runtime", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other connector generation", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"other workspace", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.WorkspaceID = "other" }},
		{"other attachment", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.AttachmentDigest = hash("other") }},
		{"other check", 1, func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.CheckID = checkOtherID }},
		{"not acknowledged", 1, func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			f.s.sessionFixture().SetStatusCheck(checkID, "")
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(check.Status, checkID)
			f.armed(checkParent, checkID)
			reads := f.status.reads
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before := f.state()
			digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), parent, scope)
			if checkClass(err) != "unavailable" || digest != "" || f.status.reads-reads != row.reads || f.state() != before {
				t.Fatal(checkClass(err), digest, f.status.reads-reads, f.state())
			}
		})
	}
	t.Run("no proof", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(check.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, scope)
		if checkClass(err) != "unavailable" || digest != "" {
			t.Fatal(checkClass(err), digest)
		}
	})
	t.Run("pending proof", func(t *testing.T) {
		// An unarmed slot has no parent, so the empty parent passes the slot
		// check and the pending proof is what refuses.
		f := newCheckNativeFixture(t, false)
		scope := f.scope(check.Bootstrap, "")
		f.pend()
		digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), "", scope)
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
	const cleared = `parent="" expected="" ack="" send=false`
	t.Run("an empty request waits for the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		f.armed(checkParent, checkID)
		before := f.state()
		err := f.admitted("retire", func(ctx context.Context) error {
			return f.s.RetireOriginalConnectionCheck(ctx, "", check.Scope{})
		})
		if checkClass(err) != "unavailable" || f.state() != before {
			t.Fatal(checkClass(err), f.state())
		}
	})
	for _, row := range []struct {
		name, want string
		prepare    func(f *checkNativeFixture, scope *check.Scope, parent *string)
	}{
		{"no slot", "unavailable", func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.close() }},
		{"other parent", "unavailable", func(_ *checkNativeFixture, _ *check.Scope, parent *string) { *parent = checkOtherParent }},
		{"other runtime", "unavailable", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.RuntimeID = "other" }},
		{"other backend generation", "unavailable", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BackendGeneration = "other" }},
		{"other check", "unavailable", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.CheckID = checkOtherID }},
		{"other build", "ok", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.BuildID = "other" }},
		{"other connector generation", "ok", func(_ *checkNativeFixture, scope *check.Scope, _ *string) { scope.ConnectorGeneration = "7" }},
		{"closing", "ok", func(f *checkNativeFixture, _ *check.Scope, _ *string) {
			f.s.sessionFixture().MarkClosing(true)
			f.t.Cleanup(func() { f.s.sessionFixture().MarkClosing(false) })
		}},
		{"startup uncertain", "ok", func(f *checkNativeFixture, _ *check.Scope, _ *string) { f.s.sessionFixture().MarkStartupUncertain() }},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, true)
			scope := f.scope(check.Status, checkID)
			f.armed(checkParent, checkID)
			reads := f.status.reads
			parent := checkParent
			row.prepare(f, &scope, &parent)
			before := f.state()
			err := f.s.RetireOriginalConnectionCheck(context.Background(), parent, scope)
			want := before
			if row.want == "ok" {
				want = cleared
			}
			if checkClass(err) != row.want || f.state() != want || f.status.reads != reads {
				t.Fatal(checkClass(err), f.state())
			}
		})
	}
	t.Run("bootstrap", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		scope := f.scope(check.Bootstrap, "")
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", scope); err != nil {
			t.Fatal(err)
		}
		if err := f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, scope); err != nil || f.state() != cleared {
			t.Fatal(err, f.state())
		}
	})
}

// NF-1512-SCOPE for the connection-check entry points: after Close and an
// Open of another runtime, requests that name the closed slot's check are
// refused and leave the new slot's armed check as it was.
func TestConnectionCheckRequestsForAClosedSlotAreRefusedAfterReopen(t *testing.T) {
	f := newCheckNativeFixture(t, true)
	old := f.scope(check.Status, checkID)
	f.armed(checkParent, checkID)
	f.close()
	in := f.input
	in.RuntimeId = "runtime-b"
	opened, err := f.s.Open(context.Background(), "reopen", in)
	if err != nil {
		t.Fatal(err)
	}
	f.opened = opened
	f.verify()
	if err = f.s.ArmOriginalStatusCheck(context.Background(), checkOtherParent, checkOtherID, f.scope(check.Status, checkOtherID)); err != nil {
		t.Fatal(err)
	}
	before := f.state()
	if err = f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, old); checkClass(err) != "unavailable" {
		t.Fatal("arm", checkClass(err))
	}
	if err = f.s.RecordOriginalStatusSend(context.Background(), checkParent, old); checkClass(err) != "unavailable" {
		t.Fatal("record", checkClass(err))
	}
	if digest, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), checkParent, old); checkClass(err) != "unavailable" || digest != "" {
		t.Fatal("confirm", checkClass(err), digest)
	}
	if err = f.s.RetireOriginalConnectionCheck(context.Background(), checkParent, old); checkClass(err) != "unavailable" {
		t.Fatal("retire", checkClass(err))
	}
	if f.state() != before {
		t.Fatal("a closed slot's request changed the new slot", f.state())
	}
}

// P6a pin: only a durably published VERIFIED retires the slot's check. The
// slot is still armed when VERIFIED is published, and a failed publication
// leaves it armed.
func TestConfirmRetiresTheSlotCheckOnlyAfterVerifiedIsPublished(t *testing.T) {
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
		probe := &verifiedProbeStore{ConnectionCheckStore: store}
		owner := connectorsvc.NewConnectionCheckOwner(probe, f.s, connectorsvc.ConnectionCheckScope{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"})
		ctx := context.Background()
		id := "0311add3-b03c-4f89-b916-aea6a0a39245"
		if _, first, err := owner.Claim(ctx, id, strings.Repeat("a", 64)); err != nil || !first {
			t.Fatal("claim", first, err)
		}
		current, err := f.s.CurrentConnectionCheck(ctx)
		if err != nil {
			t.Fatal(err)
		}
		prepared, _, err := owner.Prepare(ctx, id, connectorsvc.ConnectionCheckSelection{
			Mode: check.Status, AppName: "Farol", Model: "temporary-instant", TunnelID: "tunnel",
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
		armed := f.state()
		atPublication := ""
		probe.onVerified = func() { atPublication = f.state() }
		if fail {
			probe.err = errors.New("verified publication failed")
		}
		_, err = owner.Confirm(ctx, id)
		if atPublication != armed {
			t.Fatal("the check was retired before VERIFIED was published", atPublication)
		}
		if fail && (err == nil || f.state() != armed) || !fail && (err != nil || f.state() != `parent="" expected="" ack="" send=false`) {
			t.Fatal(fail, err, f.state())
		}
	}
}
