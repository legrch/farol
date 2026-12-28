package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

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
		return &session.VerifyResult{State: domain.VerificationState{Binding: BindingFromWire(sessionBinding)}}, nil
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
		return &session.ObserveVerificationResult{State: domain.VerificationState{Binding: BindingFromWire(sessionBinding), CheckID: &echo}}, nil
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

func TestVerificationOwnerNeedsAnOwner(t *testing.T) {
	c := &Connector{}
	if c.VerificationOwner(nil) != nil || c.VerificationOwner(&Parts{}) != nil {
		t.Fatal("a slot without an owner verified")
	}
}

// Every member of a disclosed state reaches the wire, and one it leaves out is
// left out there.
func TestADisclosedStateIsTheWiresOwn(t *testing.T) {
	binding, check, digest := BindingFromWire(sessionBinding), "check", "digest"
	e := domain.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}
	for _, test := range []struct {
		state domain.VerificationState
		want  wireVerificationState
	}{
		{domain.VerificationState{Binding: binding}, wireVerificationState{Binding: sessionBinding}},
		{domain.VerificationState{Binding: binding, CheckID: &check, ReceiptSHA256: &digest,
			Receipt: &domain.VerificationReceipt{Binding: binding, Execution: e, ChallengeSHA256: "challenge", WorkspaceID: "work", CallIDSHA256: "call", EntryCount: 2, Truncated: true}},
			wireVerificationState{Binding: sessionBinding, CheckId: &check, ReceiptSha256: &digest,
				Receipt: &wire.ComputerConnectorVerificationReceipt{Binding: sessionBinding, Execution: ExecutionToWire(e), ChallengeSha256: "challenge", WorkspaceId: "work", CallIdSha256: "call", EntryCount: 2, Truncated: true}}},
		{domain.VerificationState{Binding: binding,
			CatalogueReceipt: &domain.CatalogueReceipt{Binding: binding, Execution: e, ChallengeSHA256: "challenge", CallIDSHA256: "call", WorkspaceCount: 3}},
			wireVerificationState{Binding: sessionBinding,
				CatalogueReceipt: &wire.ComputerConnectorCatalogueVerificationReceipt{Binding: sessionBinding, Execution: ExecutionToWire(e), ChallengeSha256: "challenge", CallIdSha256: "call", WorkspaceCount: 3}}},
	} {
		if got := stateToWire(test.state); !reflect.DeepEqual(*got, test.want) {
			t.Fatalf("%+v", got)
		}
	}
}
