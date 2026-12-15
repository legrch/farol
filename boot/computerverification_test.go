package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/transport/desktop"
)

type verificationFailedNative struct {
	*settingsNativeFixture
	code string
}

func (n verificationFailedNative) Inspect(ctx context.Context, request port.ListRequest) (*port.DirectoryBinding, error) {
	_, _ = n.settingsNativeFixture.Inspect(ctx, request)
	if n.code != "" {
		return nil, authority.Fail(n.code, "native-workspace")
	}
	return nil, errors.New("native result unavailable")
}

func TestComputerConnectorVerificationFailedInspectionIsNeverRepeated(t *testing.T) {
	s, _, native, _ := verificationOpen(t)
	s.slotNow().Attachment().route.workspace = verificationFailedNative{settingsNativeFixture: native}
	method := s.verificationMethod(s.slotNow())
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
			s, journal, native, opened := verificationOpen(t)
			before := journal.revision
			s.slotNow().Attachment().route.workspace = verificationFailedNative{settingsNativeFixture: native, code: code}
			out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original"})
			if err != nil || out == nil || out.Status != "refused" || out.Code != code {
				t.Fatalf("lost classified refusal: %+v %v", out, err)
			}
			out, err = verificationInvoke(t, s.verificationObservationMethod(), wire.ComputerConnectorVerificationQuery{Binding: opened.Endpoint.Binding})
			if err != nil || out == nil || out.Status != "unknown" || out.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
				t.Fatalf("incomplete proof misclassified: %+v %v", out, err)
			}
			if native.calls != 1 || journal.revision != before || s.root.unknown {
				t.Fatal("read failure replayed List, changed journal or poisoned root", native.calls, journal.revision, before, s.root.unknown)
			}
		})
	}
}

func verificationInvoke(t *testing.T, method desktop.Method, body any) (*desktop.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return method.Handle(context.Background(), desktop.Request{RequestID: "probe", Body: raw})
}
func verificationOpen(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, journal, native, _, input := newConnectorFixture(t)
	hash := sha256.Sum256([]byte("visible-challenge"))
	value := hex.EncodeToString(hash[:])
	input.ChallengeSha256 = &value
	out, err := s.Open(context.Background(), "open", input)
	if err != nil {
		t.Fatal(err)
	}
	return s, journal, native, out
}
func verificationState(t *testing.T, out *desktop.Outcome, err error) wire.ComputerConnectorVerificationState {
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
	out, err := verificationInvoke(t, s.verificationObservationMethod(), query)
	before := verificationState(t, out, err)
	if before.Receipt != nil || native.calls != 0 {
		t.Fatal("observation invented verification or called native List")
	}
	input := wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original-call"}
	out, err = verificationInvoke(t, s.verificationMethod(s.slotNow()), input)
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
	out, err = verificationInvoke(t, s.verificationMethod(s.slotNow()), input)
	second := verificationState(t, out, err)
	if *second.Receipt != *first.Receipt || native.calls != 1 {
		t.Fatal("repeated verification replayed List or changed original call")
	}
	out, err = verificationInvoke(t, s.verificationObservationMethod(), query)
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
				native.after = func() { _, _ = s.root.guard.deactivate() }
			}
			if mode == "late-participant" {
				native.after = func() { journal.RevokeParticipant(opened.Execution.ParticipantId) }
			}
			if mode == "expired" {
				native.after = func() { journal.clock.now = journal.clock.now.Add(2 * time.Hour) }
			}
			method := s.verificationMethod(s.slotNow())
			var body any = input
			if mode == "query-binding" {
				binding := opened.Endpoint.Binding
				binding.BackendGeneration = "other"
				method = s.verificationObservationMethod()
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

func (verificationNoListingNative) List(context.Context, port.ListRequest) (*port.ListResponse, error) {
	return nil, authority.Fail("WORKSPACE_RACE_DETECTED", "native-workspace")
}

func TestComputerConnectorVerificationDoesNotEnumerateChangingChildren(t *testing.T) {
	s, _, native, _ := verificationOpen(t)
	s.slotNow().Attachment().route.workspace = verificationNoListingNative{native}
	out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "one-check"})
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
		out, err := verificationInvoke(t, s.verificationMethod(s.slotNow()), wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "original-call"})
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
