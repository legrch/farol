package custody

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/capability"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	"github.com/legrch/farol/modules/computer/app/ports/repo"
	service "github.com/legrch/farol/modules/computer/app/services/custody"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// An invented value in the shape of a key: no account accepts it.
const marker = "fixture-runtime-key-marker-0000000000"

type keyFile struct{ saved []connector.Secret }

func (k *keyFile) Stored() (bool, error) { return len(k.saved) > 0, nil }
func (k *keyFile) Digest() (string, bool, error) {
	if len(k.saved) == 0 {
		return "", false, nil
	}
	return k.saved[len(k.saved)-1].Digest(), true, nil
}
func (k *keyFile) Store(value connector.Secret) error {
	k.saved = append(k.saved, value)
	return nil
}
func (k *keyFile) Reference() (string, error) { return "file:/private/control-plane-api-key", nil }

type claimFiles map[string][]byte

func (c claimFiles) Claimed(challenge string) (bool, error) {
	_, held := c[challenge]
	return held, nil
}
func (c claimFiles) Claim(challenge string, record []byte) error {
	if _, held := c[challenge]; held {
		return repo.ClaimConsumed
	}
	c[challenge] = record
	return nil
}

type noProof struct{}

func (noProof) Proof(context.Context) (*capability.VerificationProof, error) { return nil, nil }

type routed struct {
	t       *testing.T
	methods map[string]desktop.Method
	keys    *keyFile
	claimed claimFiles
}

func route(t *testing.T) routed {
	t.Helper()
	records, _ := records(t)
	keys, claimed, ids := &keyFile{}, claimFiles{}, fence.New()
	calls := Calls{
		Custody: service.New(service.Dependencies{
			Authority: Reservation{}, Records: records, Keys: keys, Claims: claimed,
			Process: Process{Tunnel: func() client.TunnelState { return client.TunnelState{} }},
			Proofs:  noProof{}, BuildID: strings.Repeat("a", 64),
			Now: time.Now, NewID: func() string { return "00000000-0000-4000-8000-000000000002" },
		}),
		State: func(context.Context) (wire.SettingsDocumentState, error) {
			return wire.SettingsDocumentState{Sequence: "1", Served: "none"}, nil
		},
		Claim: ids.Claim,
	}
	return routed{t: t, methods: calls.Methods(), keys: keys, claimed: claimed}
}

func (r routed) call(method, operation string, body any) (*desktop.Outcome, wire.ComputerCustodyAnswer) {
	r.t.Helper()
	raw, ok := body.([]byte)
	if !ok {
		encoded, err := json.Marshal(body)
		if err != nil {
			r.t.Fatal(err)
		}
		raw = encoded
	}
	outcome, err := r.methods[method].Handle(context.Background(), desktop.Request{RequestID: "request", OperationID: operation, Body: raw})
	if err != nil || outcome == nil {
		r.t.Fatal(method, err)
	}
	if said, _ := json.Marshal(outcome); strings.Contains(string(said), marker) || strings.Contains(string(said), "control-plane-api-key") {
		r.t.Fatal(method, "an answer carries the key or names its file")
	}
	var answer wire.ComputerCustodyAnswer
	if outcome.Status == "ok" {
		if err := json.Unmarshal(outcome.Data, &answer); err != nil {
			r.t.Fatal(err)
		}
	}
	return outcome, answer
}

func change(key *string, reserved bool) wire.ComputerCustodyConfigure {
	return wire.ComputerCustodyConfigure{TunnelId: "tunnel_fixture0000000000000000000000000", Key: key, Reserved: reserved}
}

func said(code *string) string {
	if code == nil {
		return ""
	}
	return *code
}

func TestAKeyIsSavedOnceUnderItsOperation(t *testing.T) {
	r := route(t)
	key := marker
	_, answer := r.call("computer.custody.configure", "operation-1", change(&key, false))
	if answer.Status != "refused" || said(answer.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || len(r.keys.saved) != 0 {
		t.Fatal("unreserved", answer.Status, said(answer.Code))
	}
	if outcome, _ := r.call("computer.custody.configure", "operation-1", change(&key, true)); outcome.Status != "refused" || outcome.Code != codeRepeated || len(r.keys.saved) != 0 {
		t.Fatal("repeated", outcome.Status, outcome.Code)
	}
	_, answer = r.call("computer.custody.configure", "operation-2", change(&key, true))
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "1" {
		t.Fatal(answer.Status, said(answer.Code))
	}
	if len(r.keys.saved) != 1 || r.keys.saved[0].Reveal() != marker {
		t.Fatal("the key file holds another value")
	}
	_, answer = r.call("computer.custody.settle", "operation-3", struct{}{})
	if answer.Status != "done" || answer.Stored == nil || !*answer.Stored {
		t.Fatal("settle", answer.Status, said(answer.Code))
	}
}

func TestAnInvalidBodyIsRefusedWithoutItsText(t *testing.T) {
	r := route(t)
	for name, body := range map[string][]byte{
		"an unknown member": []byte(`{"tunnelId":"t","key":"` + marker + `","reserved":true,"running":false,"unresolved":false,"more":1}`),
		"a missing fact":    []byte(`{"tunnelId":"t","key":"` + marker + `"}`),
		"no JSON":           []byte(`{"key":"` + marker),
	} {
		outcome, _ := r.call("computer.custody.configure", "operation-"+name[:4], body)
		if outcome.Status == "ok" || len(r.keys.saved) != 0 {
			t.Fatal(name, outcome.Status)
		}
	}
	for _, method := range []string{"computer.custody.configure", "computer.custody.claim", "computer.custody.clear", "computer.custody.attach", "computer.custody.settle"} {
		if outcome, _ := r.call(method, "", struct{}{}); outcome.Status == "ok" {
			t.Fatal(method, "an effect without an operation ID")
		}
	}
}

func TestTheChecksOfAChallengeAnswerOverTheWire(t *testing.T) {
	r := route(t)
	challenge := sha256.Sum256([]byte("challenge"))
	digest := hex.EncodeToString(challenge[:])
	_, answer := r.call("computer.custody.attempted", "", wire.ComputerCustodyAttempted{ChallengeSha256: digest})
	if answer.Status != "done" || answer.Attempted == nil || *answer.Attempted {
		t.Fatal(answer.Status, said(answer.Code))
	}
	r.claimed[digest] = []byte("{}")
	_, answer = r.call("computer.custody.attempted", "", wire.ComputerCustodyAttempted{ChallengeSha256: digest})
	if answer.Attempted == nil || !*answer.Attempted {
		t.Fatal(answer.Status, said(answer.Code))
	}
	scope := wire.ComputerCustodyScope{TunnelId: "tunnel_fixture0000000000000000000000000", ConnectorGeneration: "1",
		ComputerGeneration: "1", RuntimeGeneration: "runtime", ChallengeSha256: digest, BuildId: strings.Repeat("a", 64)}
	// Nothing is verified or running over these fresh settings: each command is
	// refused by the key's owner and claims nothing.
	_, answer = r.call("computer.custody.claim", "operation-1", wire.ComputerCustodyClaim{Scope: scope})
	if answer.Status != "refused" || len(r.claimed) != 1 {
		t.Fatal("claim", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.clear", "operation-2", wire.ComputerCustodyClear{Scope: scope})
	if answer.Status == "unknown" || answer.Status == "" {
		t.Fatal("clear", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.attach", "operation-3", wire.ComputerCustodyAttach{Scope: &scope, Running: true})
	if answer.Status != "refused" || answer.Evidence != nil {
		t.Fatal("attach", answer.Status, said(answer.Code))
	}
}
