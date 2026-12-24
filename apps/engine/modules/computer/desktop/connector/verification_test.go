package connector

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type wireVerificationState = wire.ComputerConnectorVerificationState

// A workspace refusal keeps its code, an unconfirmed proof stays unknown and
// every other result keeps the shared mapping.
func TestVerificationOutcomeTable(t *testing.T) {
	for name, tc := range map[string]struct {
		err          error
		status, code string
	}{
		"workspace":   {workspacect.StoreUnavailable(), "refused", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE"},
		"unconfirmed": {authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "computer-policy"), "unknown", "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED"},
		"policy":      {authority.Fail("AUTHORITY_EXPIRED", "task-grant"), "refused", "AUTHORITY_EXPIRED"},
	} {
		out, err := verificationOutcome(nil, tc.err)
		if err != nil || out.Status != tc.status || out.Code != tc.code || len(out.Data) != 0 {
			t.Fatal(name, out, err)
		}
	}
	raw := errors.New("unclassified")
	if out, err := verificationOutcome(nil, raw); out != nil || err != raw {
		t.Fatal("an unclassified failure was mapped", out, err)
	}
	if out, err := verificationOutcome(&wireVerificationState{Binding: sessionBinding}, nil); err != nil || out.Status != "ok" {
		t.Fatal("state", out, err)
	}
}

// Both verification methods refuse a malformed body, an unknown field and an
// operation ID before the session, bind the request to their own slot and
// disclose the session's state unchanged.
func TestVerifyValidatesTheWireBeforeTheSession(t *testing.T) {
	slot := slotHandle{name: "published"}
	disclosed := &wireVerificationState{Binding: sessionBinding}
	var got []session.VerifyCommand
	methods := Session{Verify: func(_ context.Context, cmd session.VerifyCommand) (*session.VerifyResult, error) {
		got = append(got, cmd)
		return &session.VerifyResult{Disclosure: Disclosure{state: disclosed}}, nil
	}}.SlotMethods(slot)
	want, _ := json.Marshal(disclosed)
	for _, test := range []struct {
		method    string
		body      []byte
		catalogue bool
		workspace string
	}{
		{"computer.connector.verify", sessionJSON(t, "ComputerConnectorVerify", wire.ComputerConnectorVerify{Challenge: "challenge", WorkspaceId: "work", CallId: "call"}), false, "work"},
		{"computer.connector.catalogueverify", sessionJSON(t, "ComputerConnectorCatalogueVerify", wire.ComputerConnectorCatalogueVerify{Challenge: "challenge", CallId: "call"}), true, ""},
	} {
		got = nil
		method := methods[test.method]
		for name, request := range map[string]envelope.Request{
			"malformed body": {Body: []byte("{")},
			"unknown field":  {Body: sessionUnknown(test.body)},
			"operation ID":   {OperationID: "verify", Body: test.body},
		} {
			out, err := method.Handle(context.Background(), request)
			requireInvalid(t, test.method+" "+name, out, err)
		}
		out, err := method.Handle(context.Background(), envelope.Request{Body: test.body})
		if err != nil || out.Status != "ok" || string(out.Data) != string(want) {
			t.Fatal(test.method, out, err)
		}
		command := session.VerifyCommand{Slot: slot, Catalogue: test.catalogue, Challenge: "challenge", WorkspaceID: test.workspace, CallID: "call"}
		if len(got) != 1 || got[0] != command {
			t.Fatal(test.method, got)
		}
	}
	// The workspace request shape is not the catalogue request shape.
	out, err := methods["computer.connector.catalogueverify"].Handle(context.Background(), envelope.Request{Body: sessionJSON(t, "ComputerConnectorVerify", wire.ComputerConnectorVerify{Challenge: "challenge", WorkspaceId: "work", CallId: "call"})})
	requireInvalid(t, "crossed shape", out, err)
}

// The observation refuses a malformed body, an unknown field and an
// operation ID before the session; it echoes only the check ID the session
// reports and keeps a refusal's code.
func TestVerificationObservationReportsTheSessionCheckID(t *testing.T) {
	check := "check"
	query := wire.ComputerConnectorVerificationQuery{Binding: sessionBinding, CheckId: &check}
	body := sessionJSON(t, "ComputerConnectorVerificationQuery", query)
	echo := "echoed"
	var refuse error
	var got []session.ObserveVerificationQuery
	method := Session{ObserveVerification: func(_ context.Context, q session.ObserveVerificationQuery) (*session.ObserveVerificationResult, error) {
		got = append(got, q)
		if refuse != nil {
			return nil, refuse
		}
		return &session.ObserveVerificationResult{Disclosure: Disclosure{state: &wireVerificationState{Binding: sessionBinding}}, CheckID: &echo}, nil
	}}.Methods()["computer.connector.verification"]
	for name, request := range map[string]envelope.Request{
		"malformed body": {Body: []byte("{")},
		"unknown field":  {Body: sessionUnknown(body)},
		"operation ID":   {OperationID: "observe", Body: body},
	} {
		out, err := method.Handle(context.Background(), request)
		requireInvalid(t, name, out, err)
	}
	out, err := method.Handle(context.Background(), envelope.Request{Body: body})
	want, _ := json.Marshal(wireVerificationState{Binding: sessionBinding, CheckId: &echo})
	if err != nil || out.Status != "ok" || string(out.Data) != string(want) {
		t.Fatal("observation", out, err)
	}
	if len(got) != 1 || got[0].Slot != nil || got[0].Binding != BindingFromWire(sessionBinding) || got[0].CheckID == nil || *got[0].CheckID != check {
		t.Fatal("observation query", got)
	}
	refuse = authority.Fail("COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED", "computer-policy")
	if out, err := method.Handle(context.Background(), envelope.Request{Body: body}); err != nil || out.Status != "unknown" || out.Code != "COMPUTER_CONNECTOR_VERIFICATION_UNCONFIRMED" {
		t.Fatal("unconfirmed observation", out, err)
	}
}

// proofDouble is a verification owner with one current proof.
type proofDouble struct {
	capability.VerificationOwner
	proof *capability.ConnectorVerification
	err   error
}

func (p proofDouble) CurrentVerification(context.Context) (*capability.ConnectorVerification, error) {
	return p.proof, p.err
}

// leaseDouble records the participant of its one final disclosure.
type leaseDouble struct {
	participants []string
	err          error
}

func (l *leaseDouble) Binding() peer.TaskBinding { return peer.TaskBinding{} }
func (l *leaseDouble) WithSnapshot(_ context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	l.participants = append(l.participants, participant)
	if l.err != nil {
		return l.err
	}
	return inspect(port.AccessSnapshot{})
}

// The state carries the receipt of the current proof and its digest over the
// exact receipt bytes, and is disclosed through the lease once.
func TestVerificationStateDisclosesTheCurrentProofThroughTheLease(t *testing.T) {
	binding := BindingFromWire(sessionBinding)
	e := domain.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}
	digest := sha256.Sum256([]byte("challenge"))
	call := sha256.Sum256([]byte("call"))
	for _, test := range []struct {
		name  string
		proof *capability.ConnectorVerification
		check func(*wireVerificationState) bool
	}{
		{"no proof", nil, func(s *wireVerificationState) bool {
			return s.Receipt == nil && s.CatalogueReceipt == nil && s.ReceiptSha256 == nil
		}},
		{"workspace", &capability.ConnectorVerification{ChallengeDigest: digest, WorkspaceID: "work", CallID: "call", EntryCount: 2, Truncated: true}, func(s *wireVerificationState) bool {
			r := s.Receipt
			raw, _ := json.Marshal(r)
			sum := sha256.Sum256(raw)
			return r != nil && s.CatalogueReceipt == nil && r.Binding == sessionBinding && r.Execution == ExecutionToWire(e) && r.WorkspaceId == "work" &&
				r.ChallengeSha256 == hex.EncodeToString(digest[:]) && r.CallIdSha256 == hex.EncodeToString(call[:]) && r.EntryCount == 2 && r.Truncated &&
				s.ReceiptSha256 != nil && *s.ReceiptSha256 == hex.EncodeToString(sum[:])
		}},
		{"catalogue", &capability.ConnectorVerification{ChallengeDigest: digest, CallID: "call", Catalogue: true}, func(s *wireVerificationState) bool {
			r := s.CatalogueReceipt
			raw, _ := json.Marshal(r)
			sum := sha256.Sum256(raw)
			return r != nil && s.Receipt == nil && r.Binding == sessionBinding && r.Execution == ExecutionToWire(e) && r.WorkspaceCount == 0 &&
				r.CallIdSha256 == hex.EncodeToString(call[:]) && s.ReceiptSha256 != nil && *s.ReceiptSha256 == hex.EncodeToString(sum[:])
		}},
	} {
		lease := &leaseDouble{}
		disclosed, err := VerificationState(context.Background(), proofDouble{proof: test.proof}, binding, e, lease)
		state := disclosed.state
		if err != nil || state == nil || state.Binding != sessionBinding || !test.check(state) || len(lease.participants) != 1 || lease.participants[0] != "participant" {
			t.Fatalf("%s: %+v, %v, %v", test.name, state, err, lease.participants)
		}
	}
	crossed := &capability.ConnectorVerification{ChallengeDigest: digest, CallID: "call", Catalogue: true, WorkspaceID: "work"}
	lease := &leaseDouble{}
	var failure *workspacect.Failure
	if state, err := VerificationState(context.Background(), proofDouble{proof: crossed}, binding, e, lease); state.state != nil || !errors.As(err, &failure) ||
		failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || len(lease.participants) != 0 {
		t.Fatal("a catalogue proof naming a workspace was disclosed", state, err)
	}
	refused := authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	lease = &leaseDouble{err: refused}
	if state, err := VerificationState(context.Background(), proofDouble{}, binding, e, lease); state.state != nil || err != refused {
		t.Fatal("the lease's refusal was lost", state, err)
	}
	owner := errors.New("owner")
	lease = &leaseDouble{}
	if state, err := VerificationState(context.Background(), proofDouble{err: owner}, binding, e, lease); state.state != nil || err != owner || len(lease.participants) != 0 {
		t.Fatal("the owner's failure was lost", state, err)
	}
}

// A disclosure encodes as exactly its wire state, before and after an
// observation sets the echoed check ID on that same state.
func TestDisclosureEncodesAsItsWireState(t *testing.T) {
	digest := "<&> "
	state := &wire.ComputerConnectorVerificationState{Binding: sessionBinding, ReceiptSha256: &digest}
	encode := func(value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	disclosed := Disclosure{state: state}
	if got, want := encode(disclosed), encode(state); !bytes.Equal(got, want) {
		t.Fatalf("disclosure = %s; want %s", got, want)
	}
	check := "check"
	observed := disclosed.Observed(&check)
	if state.CheckId != &check {
		t.Fatal("the observation did not report its check ID on the state")
	}
	if got, want := encode(observed), encode(state); !bytes.Equal(got, want) {
		t.Fatalf("observed = %s; want %s", got, want)
	}
}

func TestVerificationOwnerNeedsAnOwner(t *testing.T) {
	c := &Connector{}
	if c.VerificationOwner(nil) != nil || c.VerificationOwner(&Parts{}) != nil {
		t.Fatal("a slot without an owner verified")
	}
}

// The proof digest covers exactly these bytes, byte arrays as number lists.
func TestProofDigestInputBytes(t *testing.T) {
	const want = `{"Host":{"ProfileID":"profile","BackendGeneration":"backend","BuildID":"build","RuntimeID":"runtime","LaunchDigest":"launch","ConnectorGeneration":18446744073709551615},"Binding":{"OwnerID":"owner","SessionID":"session","TaskID":"a\u003cb\u003e\u0026c\u2028ж","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn"},"ChallengeDigest":[1,2,255,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"WorkspaceID":"work","CallID":"call","EntryCount":4294967295,"Truncated":true,"Catalogue":false}`
	proof := capability.ConnectorVerification{
		Host:            repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: "launch", ConnectorGeneration: 18446744073709551615},
		Binding:         peer.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "a<b>&c\u2028ж", TaskEpoch: 9007199254740993}, ParticipantID: "participant", TurnID: "turn"},
		ChallengeDigest: [32]byte{1, 2, 255}, WorkspaceID: "work", CallID: "call", EntryCount: 4294967295, Truncated: true,
	}
	digests := func(proof capability.ConnectorVerification, want string) {
		t.Helper()
		sum := sha256.Sum256([]byte(want))
		if got, err := (&Connector{}).ProofDigest(proof); err != nil || got != hex.EncodeToString(sum[:]) {
			t.Fatalf("proof digest %s %v is not the digest of %s", got, err, want)
		}
	}
	digests(proof, want)
	// The fields the vector above leaves empty count as well.
	proof.Truncated, proof.Catalogue = false, true
	digests(proof, strings.Replace(want, `"Truncated":true,"Catalogue":false`, `"Truncated":false,"Catalogue":true`, 1))
	// No field is left out for being empty.
	digests(capability.ConnectorVerification{}, `{"Host":{"ProfileID":"","BackendGeneration":"","BuildID":"","RuntimeID":"","LaunchDigest":"","ConnectorGeneration":0},"Binding":{"OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","TurnID":""},"ChallengeDigest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"WorkspaceID":"","CallID":"","EntryCount":0,"Truncated":false,"Catalogue":false}`)
}
