package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// verificationFailedNative fails every inspection while fail is set, with
// code when one is given. It is the root's native before Open, so the slot's
// route inspects through it.
type verificationFailedNative struct {
	*settingsNativeFixture
	fail bool
	code string
}

func (n *verificationFailedNative) Inspect(ctx context.Context, request computerstore.ListRequest) (*computerstore.DirectoryBinding, error) {
	if !n.fail {
		return n.settingsNativeFixture.Inspect(ctx, request)
	}
	_, _ = n.settingsNativeFixture.Inspect(ctx, request)
	if n.code != "" {
		return nil, authority.Fail(n.code, "native-workspace")
	}
	return nil, errors.New("native result unavailable")
}

func TestComputerConnectorVerificationFailedInspectionIsNeverRepeated(t *testing.T) {
	s, _, native, _ := verificationOpenThrough(t, func(native *settingsNativeFixture) computerstore.Files {
		return &verificationFailedNative{settingsNativeFixture: native, fail: true}
	})
	method := connectorEndpointOf(t, s).methods["computer.connector.verify"]
	for _, call := range []string{"original", "must-not-repeat"} {
		out, err := verificationInvoke(t, method, wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: call})
		if err == nil && out != nil && out.Status == "ok" {
			t.Fatal("failed List became success")
		}
		if native.calls != 1 {
			t.Fatal("failed challenge repeated native List", native.calls)
		}
	}
}

func TestComputerConnectorVerificationPreservesInspectionRefusalWithoutPoisoning(t *testing.T) {
	for _, code := range []string{"WORKSPACE_RACE_DETECTED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_PATH_REFUSED"} {
		t.Run(code, func(t *testing.T) {
			s, journal, native, opened := verificationOpenThrough(t, func(native *settingsNativeFixture) computerstore.Files {
				return &verificationFailedNative{settingsNativeFixture: native, fail: true, code: code}
			})
			before := journal.revision
			out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original"})
			if err != nil || out == nil || out.Status != "refused" || out.Code != code {
				t.Fatalf("lost classified refusal: %+v %v", out, err)
			}
			out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding})
			if err != nil || out == nil || out.Status != "unknown" || out.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
				t.Fatalf("incomplete proof misclassified: %+v %v", out, err)
			}
			if native.calls != 1 || journal.revision != before || s.root.rootState().Unknown() {
				t.Fatal("read failure replayed List, changed journal or poisoned root", native.calls, journal.revision, before, s.root.rootState().Unknown())
			}
		})
	}
}

func verificationInvoke(t *testing.T, method envelope.Method, body any) (*envelope.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return method.Handle(context.Background(), envelope.Request{RequestID: "probe", Body: raw})
}

func verificationOpen(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	return verificationOpenThrough(t, nil)
}

// verificationOpenThrough opens with the root's native replaced by
// wrap(native) first, so the slot's route uses the wrapper. A nil wrap keeps
// the native.
func verificationOpenThrough(t *testing.T, wrap func(*settingsNativeFixture) computerstore.Files) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, journal, native, _, input := newConnectorFixture(t)
	if wrap != nil {
		s.root.native = wrap(native)
	}
	hash := sha256.Sum256([]byte("visible-challenge"))
	value := hex.EncodeToString(hash[:])
	input.ChallengeSha256 = &value
	out := connectorOpen(t, s, "open", input)
	return s, journal, native, out
}

func verificationState(t *testing.T, out *envelope.Outcome, err error) wire.ComputerConnectorVerificationState {
	t.Helper()
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatalf("verification failed: %+v %v", out, err)
	}
	if err := wire.Validate("ComputerConnectorVerificationState", out.Data); err != nil {
		t.Fatal(err)
	}
	var state wire.ComputerConnectorVerificationState
	if err := json.Unmarshal(out.Data, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestComputerConnectorVerificationUsesOneInspectionAndCurrentHostObservation(t *testing.T) {
	s, _, native, opened := verificationOpen(t)
	query := wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}
	out, err := verificationInvoke(t, s.Methods()["computer.connector.verification"], query)
	before := verificationState(t, out, err)
	if before.Receipt != nil || native.calls != 0 {
		t.Fatal("observation invented verification or called native List")
	}
	input := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original-call"}
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], input)
	first := verificationState(t, out, err)
	if first.Receipt == nil || first.ReceiptSha256 == nil || first.Receipt.Binding != opened.Endpoint.Binding || first.Receipt.Execution != opened.Execution || first.Receipt.EntryCount != 0 || native.calls != 1 {
		t.Fatalf("missing exact Go proof: %+v", first)
	}
	raw, _ := json.Marshal(first.Receipt)
	hash := sha256.Sum256(raw)
	if *first.ReceiptSha256 != hex.EncodeToString(hash[:]) {
		t.Fatal("receipt digest mismatch")
	}
	input.CallId = "later-observation"
	out, err = verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], input)
	second := verificationState(t, out, err)
	if *second.Receipt != *first.Receipt || native.calls != 1 {
		t.Fatal("repeated verification replayed List or changed original call")
	}
	out, err = verificationInvoke(t, s.Methods()["computer.connector.verification"], query)
	third := verificationState(t, out, err)
	if *third.Receipt != *first.Receipt || native.calls != 1 {
		t.Fatal("host observation changed proof")
	}
}

func TestComputerConnectorVerificationRejectsWrongOrLateState(t *testing.T) {
	for _, mode := range []string{"challenge", "workspace", "late-host", "late-participant", "expired", "query-binding", "withdrawn"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, native, opened := verificationOpen(t)
			input := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "call"}
			if mode == "challenge" {
				input.Challenge = "wrong"
			}
			if mode == "workspace" {
				input.WorkspaceId = "foreign"
			}
			if mode == "late-host" {
				native.after = func() { _, _ = s.root.rootState().Withdraw() }
			}
			if mode == "late-participant" {
				native.after = func() { journal.RevokeParticipant(opened.Execution.ParticipantId) }
			}
			if mode == "expired" {
				native.after = func() { journal.clock.now = journal.clock.now.Add(2 * time.Hour) }
			}
			method := connectorEndpointOf(t, s).methods["computer.connector.verify"]
			var body any = input
			if mode == "query-binding" {
				binding := opened.Endpoint.Binding
				binding.BackendGeneration = "other"
				method = s.Methods()["computer.connector.verification"]
				body = wire.ComputerConnectorVerificationQuery{Binding: binding}
			}
			if mode == "withdrawn" {
				if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
					t.Fatal(err)
				}
			}
			out, err := verificationInvoke(t, method, body)
			if err == nil && out != nil && out.Status == "ok" {
				t.Fatal("invalid proof disclosed")
			}
			if (mode == "challenge" || mode == "workspace" || mode == "query-binding" || mode == "withdrawn") && native.calls != 0 {
				t.Fatal("refused verification reached native IO")
			}
		})
	}
}

// The verifier must not inherit List's child-inventory consistency requirement.
// Native Inspect owns physical no-follow/root checks; this double proves routing.
type verificationNoListingNative struct{ *settingsNativeFixture }

func (verificationNoListingNative) List(context.Context, computerstore.ListRequest) (*computerstore.ListResponse, error) {
	return nil, authority.Fail("WORKSPACE_RACE_DETECTED", "native-workspace")
}

func TestComputerConnectorVerificationDoesNotEnumerateChangingChildren(t *testing.T) {
	s, _, native, _ := verificationOpenThrough(t, func(native *settingsNativeFixture) computerstore.Files {
		return verificationNoListingNative{native}
	})
	out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "one-check"})
	state := verificationState(t, out, err)
	if state.Receipt == nil || state.Receipt.EntryCount != 0 || state.Receipt.Truncated || native.calls != 1 {
		t.Fatalf("directory-only verification lost exact proof: %+v", state)
	}
}

// The verification receipt digest crosses the wire as ReceiptSha256. The
// receipt carries per-run identifiers (binding, execution), so they are replaced
// by fixed values and everything the verification code itself derives is kept:
// the challenge, the hashed call ID, the workspace, the counts and the JSON
// encoding. The expected values are golden values taken from main 17c02f23; a
// move of the connector must not change them.
func TestComputerConnectorVerificationReceiptDigestIsGolden(t *testing.T) {
	fixedBinding := wire.ComputerConnectorBinding{BuildId: "golden-build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}
	fixedExecution := wire.ComputerConnectorExecution{OwnerId: "owner", SessionId: strings.Repeat("1", 32), TaskId: strings.Repeat("2", 32), TaskEpoch: "1", ParticipantId: strings.Repeat("3", 32), TurnId: strings.Repeat("4", 32), Generation: "1"}
	digest := func(value any) (string, string) {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		return string(raw), hex.EncodeToString(sum[:])
	}
	t.Run("workspace", func(t *testing.T) {
		s, _, _, opened := verificationOpen(t)
		out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original-call"})
		state := verificationState(t, out, err)
		if state.Receipt == nil || state.ReceiptSha256 == nil || state.Receipt.Binding != opened.Endpoint.Binding || state.Receipt.Execution != opened.Execution {
			t.Fatalf("missing proof: %+v", state)
		}
		if _, produced := digest(state.Receipt); produced != *state.ReceiptSha256 {
			t.Fatal("production digest does not cover the production receipt")
		}
		receipt := *state.Receipt
		receipt.Binding, receipt.Execution = fixedBinding, fixedExecution
		body, got := digest(receipt)
		const wantBody = `{"binding":{"buildId":"golden-build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"execution":{"ownerId":"owner","sessionId":"11111111111111111111111111111111","taskId":"22222222222222222222222222222222","taskEpoch":"1","participantId":"33333333333333333333333333333333","turnId":"44444444444444444444444444444444","generation":"1"},"challengeSha256":"64a9515c2cd6701e3e5892586145d620b55a26bd64fff123502a8b2852354e2b","workspaceId":"work","callIdSha256":"5eafd32367f43b77aeb260a39d9380f5a34eb93d669ee5491d54d6644c13d7b2","entryCount":0,"truncated":false}`
		const wantDigest = "340725531ab1e5b0433ab51b7a99d09bfcaf3c168675bc45ed3410979e85e293"
		if body != wantBody || got != wantDigest {
			t.Fatalf("workspace receipt changed: %s %s", body, got)
		}
	})
	t.Run("catalogue", func(t *testing.T) {
		_, _, _, endpoint, opened := emptyVerificationOpen(t)
		out, err := verificationInvoke(t, endpoint.methods["computer.connector.catalogueverify"], wire.ComputerConnectorCatalogueVerify{Challenge: "visible-challenge", CallId: "original-catalogue"})
		state := verificationState(t, out, err)
		if state.CatalogueReceipt == nil || state.ReceiptSha256 == nil || state.CatalogueReceipt.Binding != opened.Endpoint.Binding || state.CatalogueReceipt.Execution != opened.Execution {
			t.Fatalf("missing proof: %+v", state)
		}
		if _, produced := digest(state.CatalogueReceipt); produced != *state.ReceiptSha256 {
			t.Fatal("production digest does not cover the production receipt")
		}
		receipt := *state.CatalogueReceipt
		receipt.Binding, receipt.Execution = fixedBinding, fixedExecution
		body, got := digest(receipt)
		const wantBody = `{"binding":{"buildId":"golden-build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"execution":{"ownerId":"owner","sessionId":"11111111111111111111111111111111","taskId":"22222222222222222222222222222222","taskEpoch":"1","participantId":"33333333333333333333333333333333","turnId":"44444444444444444444444444444444","generation":"1"},"challengeSha256":"64a9515c2cd6701e3e5892586145d620b55a26bd64fff123502a8b2852354e2b","callIdSha256":"e5282f9bec9e4dd187a609180d30c3574bfa4c2818f4bccecac733d574cede61","workspaceCount":0}`
		const wantDigest = "907ed06f77939066a48732197dbb840d5bc29bbc1fadcea585f8c0a86a6123d2"
		if body != wantBody || got != wantDigest {
			t.Fatalf("catalogue receipt changed: %s %s", body, got)
		}
	})
}

// checkStatusStore is the root Store with a Status the test controls: a
// failure, an absent approval, and a probe that runs inside the read.
type checkStatusStore struct {
	*settingsStoreFixture
	err      error
	absent   bool
	onStatus func()
	reads    int
}

func (s *checkStatusStore) Status(ctx context.Context) (accessrepo.Status, error) {
	s.reads++
	if s.onStatus != nil {
		s.onStatus()
	}
	if s.err != nil {
		return accessrepo.Status{}, s.err
	}
	status, err := s.settingsStoreFixture.Status(ctx)
	if s.absent {
		status.ApprovalPresent = false
	}
	return status, err
}

// checkNativeFixture is one opened connector slot with the visible
// challenge, a build ID a check scope accepts and the Store above.
type checkNativeFixture struct {
	t        *testing.T
	s        *computerConnector
	journal  *connectorJournalFixture
	status   *checkStatusStore
	native   *settingsNativeFixture
	failing  *verificationFailedNative
	endpoint *connectorEndpointFixture
	input    wire.ComputerConnectorOpen
	opened   *wire.ComputerConnectorOpened
	// proof is the digest of the slot's current proof, kept when verify
	// records it.
	proof string
}

// newCheckNativeFixture opens the slot; verified also records its one
// original workspace verification, so the slot has a current proof.
func newCheckNativeFixture(t *testing.T, verified bool) *checkNativeFixture {
	t.Helper()
	previous := BuildID
	BuildID = strings.Repeat("b", 64)
	t.Cleanup(func() { BuildID = previous })
	s, journal, native, endpoint, input := newConnectorFixture(t)
	failing := &verificationFailedNative{settingsNativeFixture: native}
	s.root.native = failing
	status := &checkStatusStore{settingsStoreFixture: journal.settingsStoreFixture}
	s.root.store = status
	digest := sha256.Sum256([]byte("visible-challenge"))
	challenge := hex.EncodeToString(digest[:])
	input.ChallengeSha256 = &challenge
	opened := connectorOpen(t, s, "open", input)
	t.Cleanup(func() { _ = s.Shutdown() })
	f := &checkNativeFixture{t: t, s: s, journal: journal, status: status, native: native, failing: failing, endpoint: endpoint, input: input, opened: opened}
	if verified {
		f.verify()
	}
	return f
}

func (f *checkNativeFixture) verify() {
	f.t.Helper()
	out, err := verificationInvoke(f.t, connectorEndpointOf(f.t, f.s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "check-call"})
	_ = verificationState(f.t, out, err)
	f.recordProof()
}

// recordProof keeps the digest of the slot's current proof, as the
// connection-check read reports it. That Store read is the fixture's own and
// is not counted.
func (f *checkNativeFixture) recordProof() {
	f.t.Helper()
	reads := f.status.reads
	current, err := f.s.CurrentConnectionCheck(context.Background())
	f.status.reads = reads
	if err != nil || !current.ProofCurrent {
		f.t.Fatal("no current proof after verification", err)
	}
	f.proof = current.ProofDigest
}

// pend leaves the slot's one verification attempt reserved without a proof.
func (f *checkNativeFixture) pend() {
	f.t.Helper()
	f.failing.fail = true
	defer func() { f.failing.fail = false }()
	out, err := verificationInvoke(f.t, connectorEndpointOf(f.t, f.s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "pending-call"})
	if err == nil && out != nil && out.Status == "ok" {
		f.t.Fatal("a failed inspection recorded a proof")
	}
}

// proofDigest is the digest of the slot's current proof, "" without one.
func (f *checkNativeFixture) proofDigest() string {
	f.t.Helper()
	return f.proof
}

// scope is a valid check scope of mode for the current slot. A Status scope
// names checkID and the current proof; a Bootstrap scope carries the visible
// challenge and no check ID.
func (f *checkNativeFixture) scope(mode connectorcheck.Mode, checkID string) connectorcheck.Scope {
	f.t.Helper()
	hash := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	b := connectorEndpointOf(f.t, f.s).opened(f.t).Endpoint.Binding
	scope := connectorcheck.Scope{Mode: mode, ScopeDigest: hash("scope"), BuildID: b.BuildID, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: "3", TunnelID: "tunnel", AppName: "app", WorkspaceID: "work",
		ChallengeDigest: hash("visible-challenge"), Model: "temporary-instant", PromptDigest: hash("prompt"), DocumentDigest: hash("document")}
	if mode == connectorcheck.Status {
		scope.CheckID, scope.AttachmentDigest = checkID, f.proofDigest()
		if scope.AttachmentDigest == "" {
			scope.AttachmentDigest = hash("no proof")
		}
	} else {
		scope.Challenge = "visible-challenge"
	}
	if !connectorcheck.ValidScope(scope) {
		f.t.Fatalf("fixture scope is not valid: %+v", scope)
	}
	return scope
}

// checkObserved is what confirmation discloses of the slot's check without
// changing it: the parent and check a Status confirmation accepts and the
// parent a Bootstrap confirmation accepts, among the fixture's parents and
// checks, each with the fixture's scope. A confirmation must name the exact
// armed scope, so a Status check is never accepted as Bootstrap. Without a
// usable slot or a proof nothing is accepted.
type checkObserved struct{ status, statusID, bootstrap string }

// observed reads checkObserved through ConfirmOriginalConnectionCheck. The
// slot's exact check state (parent, expectation, acknowledgement and
// recorded Send) is no longer read here; the session tests pin every
// transition and every refusal that changes nothing:
// TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck,
// TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent,
// TestConfirmCheckReturnsTheCorrelationOfTheAcknowledgedCheck,
// TestRetireCheckClearsTheMatchingCheckEvenOfAClosingSlot and
// TestObserveVerificationAcknowledgesOnlyTheArmedCheck. The probes' Store
// reads are not counted.
func (f *checkNativeFixture) observed() checkObserved {
	f.t.Helper()
	reads, hook := f.status.reads, f.status.onStatus
	f.status.onStatus = nil
	defer func() { f.status.reads, f.status.onStatus = reads, hook }()
	var out checkObserved
	for _, parent := range []string{checkParent, checkOtherParent} {
		for _, id := range []string{checkID, checkOtherID} {
			if _, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), parent, f.scope(connectorcheck.Status, id)); err == nil {
				out.status, out.statusID = parent, id
			}
		}
		if _, err := f.s.ConfirmOriginalConnectionCheck(context.Background(), parent, f.scope(connectorcheck.Bootstrap, "")); err == nil {
			out.bootstrap = parent
		}
	}
	return out
}

// closeFails leaves the slot current and closing after a Close its
// endpoint failed.
func (f *checkNativeFixture) closeFails() {
	f.t.Helper()
	f.endpoint.closeFails(f.t, f.s)
}

// uncertain closes the slot and opens the next one startup-uncertain, with
// the fixture's challenge.
func (f *checkNativeFixture) uncertain() {
	f.t.Helper()
	f.close()
	in := f.input
	in.RuntimeId = "runtime-uncertain"
	f.opened = f.endpoint.openUncertain(f.t, f.s, "reopen-uncertain", in)
}

// unadmitted runs call while the test holds the connector admission: the
// call must decide without waiting for it.
func (f *checkNativeFixture) unadmitted(call func(context.Context) error) error {
	f.t.Helper()
	release, err := f.s.sessionFixture().Hold(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- call(context.Background()) }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		f.t.Fatal("the call waited for the admission")
	}
	return nil
}

// admitted requires call to wait for the held admission and returns its
// result after release.
func (f *checkNativeFixture) admitted(name string, call func(context.Context) error) error {
	f.t.Helper()
	release, err := f.s.sessionFixture().Hold(context.Background())
	if err != nil {
		f.t.Fatal(err)
	}
	done := connectorGateQueue(f.t, name, func() <-chan connectorGateResult {
		result := make(chan connectorGateResult, 1)
		go func() { result <- connectorGateResult{err: call(context.Background())} }()
		return result
	})
	release()
	return connectorGateResultOf(f.t, name, done).err
}

// checkClass names an error the way the pins compare it: "ok", the exact
// store-unavailable failure, or a classified owner failure.
func checkClass(err error) string {
	var workspace *workspacect.Failure
	var policy *authority.Failure
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &workspace) && workspace.Code == "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" && workspace.Source == "authority-store" && workspace.Retry == "never":
		return "unavailable"
	case errors.As(err, &policy):
		return "authority " + policy.Code + " " + policy.Source
	}
	return "other " + err.Error()
}

// outcomeClass names a handler result the way the pins compare it.
func outcomeClass(out *envelope.Outcome, err error) string {
	if err != nil || out == nil {
		return fmt.Sprintf("failure %v", err)
	}
	return out.Status + " " + out.Code
}

// close closes the current slot through the host Close.
func (f *checkNativeFixture) close() {
	f.t.Helper()
	if _, err := f.s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: f.opened.Endpoint.Binding}); err != nil {
		f.t.Fatal(err)
	}
}

// armed arms a Status check, records its Send and acknowledges it on the
// slot's own socket with its exact ID.
func (f *checkNativeFixture) armed(parent, id string) {
	f.t.Helper()
	scope := f.scope(connectorcheck.Status, id)
	if err := f.s.ArmOriginalStatusCheck(context.Background(), parent, id, scope); err != nil {
		f.t.Fatal(err)
	}
	if err := f.s.RecordOriginalStatusSend(context.Background(), parent, scope); err != nil {
		f.t.Fatal(err)
	}
	query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &id}
	out, err := verificationInvoke(f.t, f.endpoint.methods["computer.connector.verification"], query)
	if state := verificationState(f.t, out, err); state.CheckId == nil || *state.CheckId != id {
		f.t.Fatal("the slot's socket did not acknowledge the check")
	}
}

// checkCorrelation is the confirmation digest, written out field by field so
// a change of its names, order or inputs fails.
func checkCorrelation(parent string, scope connectorcheck.Scope, proof string) string {
	raw := fmt.Sprintf(`{"parentOperationId":%q,"scopeDigest":%q,"checkId":%q,"goProofDigest":%q,"runtimeId":%q}`, parent, scope.ScopeDigest, scope.CheckID, proof, scope.RuntimeID)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// checkInvoke calls a handler with ctx, an operation ID and body.
func checkInvoke(ctx context.Context, method envelope.Method, operation string, body any) (*envelope.Outcome, error) {
	raw, ok := body.([]byte)
	if !ok {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	return method.Handle(ctx, envelope.Request{RequestID: "pin", OperationID: operation, Body: raw})
}

// P6a pins: the host observation and the slot's socket observation reject a
// malformed request before the admission. Under it, no slot, a closing or
// uncertain slot, another binding, and for the socket another slot, are the
// store-unavailable refusal outcome before any approval refresh or native
// effect.
func TestVerificationObservationRefusesWithTheStoreUnavailableCode(t *testing.T) {
	const refused = "refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	methods := func(f *checkNativeFixture) map[string]envelope.Method {
		return map[string]envelope.Method{"host": f.s.Methods()["computer.connector.verification"], "socket": f.endpoint.methods["computer.connector.verification"]}
	}
	t.Run("before the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, true)
		query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding}
		for name, method := range methods(f) {
			for _, row := range []struct {
				operation string
				body      any
			}{{"operation", query}, {"", []byte(`{"binding":`)}, {"", []byte(`{}`)}} {
				var out *envelope.Outcome
				err := f.unadmitted(func(ctx context.Context) error {
					var err error
					out, err = checkInvoke(ctx, method, row.operation, row.body)
					return err
				})
				if got := outcomeClass(out, err); got != "refused invalid_ingress_request" {
					t.Fatal(name, row.operation, got)
				}
			}
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(f *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func()
	}{
		{"no slot", func(f *checkNativeFixture, _ *wire.ComputerConnectorVerificationQuery) func() { f.close(); return nil }},
		{"closing", func(f *checkNativeFixture, _ *wire.ComputerConnectorVerificationQuery) func() {
			f.closeFails()
			return nil
		}},
		{"startup uncertain", func(f *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func() {
			f.uncertain()
			query.Binding = f.opened.Endpoint.Binding
			return nil
		}},
		{"other binding", func(_ *checkNativeFixture, query *wire.ComputerConnectorVerificationQuery) func() {
			query.Binding.BackendGeneration = "other"
			return nil
		}},
	} {
		for _, name := range []string{"host", "socket"} {
			t.Run(row.name+" "+name, func(t *testing.T) {
				f := newCheckNativeFixture(t, true)
				query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding}
				refreshes := 0
				f.journal.after = func() { refreshes++ }
				restore := row.prepare(f, &query)
				method := methods(f)[name]
				refreshes = 0
				out, err := checkInvoke(context.Background(), method, "", query)
				if restore != nil {
					restore()
				}
				if got := outcomeClass(out, err); got != refused || refreshes != 0 || f.native.calls != 1 {
					t.Fatal(got, refreshes, f.native.calls)
				}
			})
		}
	}
	// A socket method of another slot with the same binding: no host
	// sequence installs such a copy. The session test
	// TestObserveVerificationRefusesBeforeAnyEffectAndAcknowledgesNothingOnFailure
	// ("another slot") pins the refusal; TestVerificationRefusesAnotherOrUnsettledSlotBeforeAnyEffect
	// covers a closed slot's socket after a reopen with the same binding.
}

// acknowledged reports whether the host observation echoes id: the slot's
// armed check is id and its own socket acknowledged it. The host observation
// never acknowledges, so reading it changes nothing.
func (f *checkNativeFixture) acknowledged(id string) bool {
	f.t.Helper()
	out, err := verificationInvoke(f.t, f.s.Methods()["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &id})
	state := verificationState(f.t, out, err)
	return state.CheckId != nil && *state.CheckId == id
}

// P6a pins: the one status-check transition outside the check owner. Only
// the slot's own socket acknowledges, and only the armed check: with its
// exact ID, or argument-free once its Send is recorded and while nothing is
// acknowledged yet. The host observation never acknowledges and echoes only
// the acknowledged armed ID it is asked for. A failed observation
// acknowledges nothing. Every state here is reached through the check
// operations; a socket's acknowledgement is read back through the host
// observation. The session test TestObserveVerificationAcknowledgesOnlyTheArmedCheck
// pins the exact state after each row, including an acknowledgement of
// another check, which no host sequence leaves armed.
func TestVerificationObservationAcknowledgesOnlyTheArmedCheck(t *testing.T) {
	for _, row := range []struct {
		name, expected, ack string
		send                bool
		socket              bool
		query               string
		echo, after         string
	}{
		{"socket nothing armed", "", "", false, true, "", "", ""},
		{"socket nothing armed exact", "", "", false, true, checkID, "", ""},
		{"socket argument-free before send", checkID, "", false, true, "", "", ""},
		{"socket argument-free after send", checkID, "", true, true, "", checkID, checkID},
		{"socket argument-free already acknowledged", checkID, checkID, true, true, "", "", checkID},
		{"socket exact before send", checkID, "", false, true, checkID, checkID, checkID},
		{"socket exact again", checkID, checkID, false, true, checkID, checkID, checkID},
		{"socket other ID after send", checkID, "", true, true, checkOtherID, "", ""},
		{"host argument-free after send", checkID, "", true, false, "", "", ""},
		{"host exact unacknowledged", checkID, "", true, false, checkID, "", ""},
		{"host exact acknowledged", checkID, checkID, true, false, checkID, checkID, checkID},
		{"host argument-free acknowledged", checkID, checkID, true, false, "", "", checkID},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, row.expected != "")
			if row.expected == "" {
				if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, "", f.scope(connectorcheck.Bootstrap, "")); err != nil {
					t.Fatal(err)
				}
				f.verify()
			} else if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, row.expected, f.scope(connectorcheck.Status, row.expected)); err != nil {
				t.Fatal(err)
			}
			if row.ack != "" {
				id := row.ack
				out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &id})
				if state := verificationState(t, out, err); state.CheckId == nil || *state.CheckId != id {
					t.Fatal("the fixture's acknowledgement failed")
				}
			}
			if row.send {
				if err := f.s.RecordOriginalStatusSend(context.Background(), checkParent, f.scope(connectorcheck.Status, row.expected)); err != nil {
					t.Fatal(err)
				}
			}
			method := f.s.Methods()["computer.connector.verification"]
			if row.socket {
				method = f.endpoint.methods["computer.connector.verification"]
			}
			query := wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding}
			if row.query != "" {
				query.CheckId = &row.query
			}
			out, err := verificationInvoke(t, method, query)
			state := verificationState(t, out, err)
			echo := ""
			if state.CheckId != nil {
				echo = *state.CheckId
			}
			if echo != row.echo || f.acknowledged(checkID) != (row.after == checkID) {
				t.Fatalf("echo %q, acknowledged %v", echo, f.acknowledged(checkID))
			}
		})
	}
	t.Run("pending proof", func(t *testing.T) {
		// No check can be armed without a proof, so this proves only the
		// outcome; the session test
		// TestObserveVerificationRefusesBeforeAnyEffectAndAcknowledgesNothingOnFailure
		// ("disclosure failed") pins that a failed observation acknowledges
		// nothing.
		f := newCheckNativeFixture(t, false)
		f.pend()
		id := checkID
		out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &id})
		if got := outcomeClass(out, err); got != "unknown COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
			t.Fatal(got)
		}
	})
}

// P6a pins: verification holds the admission through every effect: each
// approval refresh, the native inspection and the final disclosure. A first
// verification refreshes twice (its own refresh and the lease admission's),
// inspects once and records the proof; a repeat refreshes twice and inspects
// nothing; an observation refreshes once.
func TestVerificationHoldsTheAdmissionThroughEveryEffect(t *testing.T) {
	f := newCheckNativeFixture(t, false)
	var refreshes, inspections []int
	f.journal.after = func() { refreshes = append(refreshes, connectorAdmissionHeld(f.s)) }
	f.native.after = func() { inspections = append(inspections, connectorAdmissionHeld(f.s)) }
	verify := f.endpoint.methods["computer.connector.verify"]
	body := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "held-call"}
	for i, want := range []string{"[1 1] [1]", "[1 1] []"} {
		refreshes, inspections = []int{}, []int{}
		out, err := verificationInvoke(t, verify, body)
		state := verificationState(t, out, err)
		if got := fmt.Sprint(refreshes, inspections); got != want || state.Receipt == nil {
			t.Fatal(i, got, want)
		}
	}
	refreshes, inspections = []int{}, []int{}
	out, err := verificationInvoke(t, f.endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding})
	if state := verificationState(t, out, err); fmt.Sprint(refreshes, inspections) != "[1] []" || state.Receipt == nil {
		t.Fatal(refreshes, inspections)
	}
}

// P6a pins: verification rejects a malformed request before the admission,
// and under it refuses a closing or uncertain slot, a method bound to a slot
// that is not the current one, and a closed slot's method after a reopen
// with the same binding, before any refresh, attempt or native effect: the
// current slot's own verification still succeeds once.
func TestVerificationRefusesAnotherOrUnsettledSlotBeforeAnyEffect(t *testing.T) {
	const refused = "refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
	body := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "refused-call"}
	t.Run("before the admission", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		for _, row := range []struct {
			operation string
			body      any
		}{{"operation", body}, {"", []byte(`{"challenge":`)}, {"", []byte(`{}`)}} {
			var out *envelope.Outcome
			err := f.unadmitted(func(ctx context.Context) error {
				var err error
				out, err = checkInvoke(ctx, f.endpoint.methods["computer.connector.verify"], row.operation, row.body)
				return err
			})
			if got := outcomeClass(out, err); got != "refused invalid_ingress_request" || f.native.calls != 0 {
				t.Fatal(row.operation, got)
			}
		}
	})
	// A method of another current slot with the same binding is not
	// reachable: the session test TestVerifyRefusesBeforeAnyEffectOrStopsAtTheFailingStep ("another
	// slot") pins its refusal.
	for _, row := range []struct {
		name    string
		prepare func(f *checkNativeFixture) (envelope.Method, func())
	}{
		{"closing", func(f *checkNativeFixture) (envelope.Method, func()) {
			f.closeFails()
			return f.endpoint.methods["computer.connector.verify"], nil
		}},
		{"startup uncertain", func(f *checkNativeFixture) (envelope.Method, func()) {
			f.uncertain()
			return f.endpoint.methods["computer.connector.verify"], nil
		}},
		{"closed slot after reopen", func(f *checkNativeFixture) (envelope.Method, func()) {
			old := f.endpoint.methods["computer.connector.verify"]
			f.close()
			opened := connectorOpen(f.t, f.s, "reopen", f.input)
			if opened.Endpoint.Binding != f.opened.Endpoint.Binding {
				f.t.Fatal("the reopened slot has another binding")
			}
			f.opened = opened
			return old, nil
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newCheckNativeFixture(t, false)
			refreshes := 0
			f.journal.after = func() { refreshes++ }
			method, restore := row.prepare(f)
			refreshes = 0
			out, err := verificationInvoke(t, method, body)
			if restore != nil {
				restore()
			}
			if got := outcomeClass(out, err); got != refused || refreshes != 0 || f.native.calls != 0 {
				t.Fatal(got, refreshes, f.native.calls)
			}
			if row.name != "closed slot after reopen" {
				// A closing or uncertain slot stays so; the session test
				// TestVerifyRefusesBeforeAnyEffectOrStopsAtTheFailingStep pins that the refusal
				// reserves no attempt.
				return
			}
			// The refusal reserved no attempt: the slot's own verification
			// still runs its one inspection.
			out, err = verificationInvoke(t, f.endpoint.methods["computer.connector.verify"], body)
			if state := verificationState(t, out, err); state.Receipt == nil || f.native.calls != 1 {
				t.Fatal("the slot's own verification failed after the refusal")
			}
		})
	}
	t.Run("closed slot observation after reopen", func(t *testing.T) {
		f := newCheckNativeFixture(t, false)
		old := f.endpoint.methods["computer.connector.verification"]
		f.close()
		f.opened = connectorOpen(t, f.s, "reopen", f.input)
		f.verify()
		if err := f.s.ArmOriginalStatusCheck(context.Background(), checkParent, checkID, f.scope(connectorcheck.Status, checkID)); err != nil {
			t.Fatal(err)
		}
		id := checkID
		out, err := verificationInvoke(t, old, wire.ComputerConnectorVerificationQuery{Binding: f.opened.Endpoint.Binding, CheckId: &id})
		if got := outcomeClass(out, err); got != refused || f.acknowledged(checkID) {
			t.Fatal(got)
		}
	})
}

// verifiedProbeStore is the durable check Store with a probe that runs as
// VERIFIED is published, and an optional failure of that publication.
type verifiedProbeStore struct {
	checksvc.Store
	onVerified func()
	err        error
}

func (s *verifiedProbeStore) AdvanceConnectionCheck(ctx context.Context, id string, phase check.Phase, receipt *check.Receipt) (check.Entry, bool, error) {
	if phase == check.Verified {
		if s.onVerified != nil {
			s.onVerified()
		}
		if s.err != nil {
			return check.Entry{}, false, s.err
		}
	}
	return s.Store.AdvanceConnectionCheck(ctx, id, phase, receipt)
}

// The inspection's failure reaches the wire only through the allowlisted
// refusal: an unclassified native error and an unlisted code are the opaque
// helper failure.
func TestComputerConnectorVerificationHidesUnlistedInspectionFailures(t *testing.T) {
	for name, code := range map[string]string{"unclassified": "", "unlisted code": "PRIVATE_NATIVE_DETAIL"} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := verificationOpenThrough(t, func(native *settingsNativeFixture) computerstore.Files {
				return &verificationFailedNative{settingsNativeFixture: native, fail: true, code: code}
			})
			out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original"})
			if err != nil || out == nil || out.Status != "refused" || out.Code != "WORKSPACE_HELPER_FAILED" || len(out.Data) != 0 {
				t.Fatalf("native detail escaped or changed class: %+v %v", out, err)
			}
		})
	}
}

// An exact repeat of a verification whose inspection failed stays unknown and
// inspects nothing again.
func TestComputerConnectorVerificationRepeatAfterFailureStaysUnknown(t *testing.T) {
	s, _, native, _ := verificationOpenThrough(t, func(native *settingsNativeFixture) computerstore.Files {
		return &verificationFailedNative{settingsNativeFixture: native, fail: true}
	})
	method := connectorEndpointOf(t, s).methods["computer.connector.verify"]
	input := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original"}
	if out, err := verificationInvoke(t, method, input); err != nil || out == nil || out.Status != "refused" {
		t.Fatal("first inspection", out, err)
	}
	out, err := verificationInvoke(t, method, input)
	if err != nil || out == nil || out.Status != "unknown" || out.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" || len(out.Data) != 0 || native.calls != 1 {
		t.Fatal("exact repeat", out, err, native.calls)
	}
}

// A new verification renews the approval twice, before the attempt and again
// at the lease admission; an exact repeat does the same, an observation once.
func TestComputerConnectorVerificationRenewsTwice(t *testing.T) {
	s, journal, _, opened := verificationOpen(t)
	refreshes := 0
	journal.after = func() { refreshes++ }
	input := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "call"}
	for _, test := range []struct {
		name   string
		method envelope.Method
		body   any
		want   int
	}{
		{"verification", connectorEndpointOf(t, s).methods["computer.connector.verify"], input, 2},
		{"exact repeat", connectorEndpointOf(t, s).methods["computer.connector.verify"], input, 2},
		{"observation", s.Methods()["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding}, 1},
	} {
		refreshes = 0
		out, err := verificationInvoke(t, test.method, test.body)
		verificationState(t, out, err)
		if refreshes != test.want {
			t.Fatal(test.name, "approval refreshes", refreshes)
		}
	}
}

// verificationSnapshots counts the journal snapshots and runs at, once, before
// the one it names.
type verificationSnapshots struct {
	*connectorJournalFixture
	calls, at int
	before    func()
}

func (j *verificationSnapshots) WithSnapshot(ctx context.Context, participantID string, inspect func(port.AccessSnapshot) error) error {
	j.calls++
	if j.calls == j.at {
		j.before()
	}
	return j.connectorJournalFixture.WithSnapshot(ctx, participantID, inspect)
}

// The last two journal reads of a verification are its disclosure's: the
// proof the owner holds and the lease's final check. A withdrawal before
// either, after the proof was recorded, discloses nothing.
func TestComputerConnectorVerificationWithdrawnBeforeDisclosureDisclosesNothing(t *testing.T) {
	verify := func(t *testing.T, last int) (*envelope.Outcome, error, int, int) {
		s, journal, native, _, input := newConnectorFixture(t)
		snapshots := &verificationSnapshots{connectorJournalFixture: journal}
		s.Journal = snapshots
		hash := sha256.Sum256([]byte("visible-challenge"))
		value := hex.EncodeToString(hash[:])
		input.ChallengeSha256 = &value
		connectorOpen(t, s, "open", input)
		start := snapshots.calls
		snapshots.at, snapshots.before = start+last, func() { _, _ = s.root.rootState().Withdraw() }
		out, err := verificationInvoke(t, connectorEndpointOf(t, s).methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "call"})
		return out, err, snapshots.calls - start, native.calls
	}
	out, err, total, _ := verify(t, 0)
	verificationState(t, out, err)
	for name, last := range map[string]int{"proof read": total - 1, "final lease check": total} {
		t.Run(name, func(t *testing.T) {
			out, err, _, calls := verify(t, last)
			if err == nil && out != nil && (out.Status == "ok" || len(out.Data) != 0) || calls != 1 {
				t.Fatal("withdrawn verification disclosed", out, err, calls)
			}
		})
	}
}
