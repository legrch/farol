package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// escaped is a text whose JSON spelling is the encoder's own.
const escaped = "a<b>&c\u2028ж\xff"

func text(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func sumOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// A close is digested as the reply the desktop reads: the journal of an original
// stop holds that digest across versions.
func TestACloseIsDigestedAsTheWireSpellsIt(t *testing.T) {
	settled := "settled"
	for _, build := range []string{"build", escaped} {
		binding := domain.Binding{BuildID: build, ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "9007199254740993"}
		wireBinding := wire.ComputerConnectorBinding{BuildId: build, ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}
		for _, tc := range []struct {
			receipt domain.CloseReceipt
			reply   wire.ComputerConnectorClosed
		}{
			{domain.CloseReceipt{Binding: binding}, wire.ComputerConnectorClosed{Binding: wireBinding, Closed: true}},
			{domain.CloseReceipt{Binding: binding, Recovery: settled}, wire.ComputerConnectorClosed{Recovery: &settled, Binding: wireBinding, Closed: true}},
		} {
			want := text(t, tc.reply)
			if got := text(t, closeOf(tc.receipt)); got != want {
				t.Fatal(got, want)
			}
			if got, err := (Digest{}).CloseDigest(tc.receipt); err != nil || got != sumOf(want) {
				t.Fatal(got, err)
			}
		}
	}
	reply := `{"recovery":"settled","binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`
	got, err := (Digest{}).CloseDigest(domain.CloseReceipt{Recovery: settled, Binding: domain.Binding{BuildID: "build", ProfileID: "profile",
		BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "9007199254740993"}})
	if err != nil || got != sumOf(reply) {
		t.Fatal(got, err)
	}
}

// A receipt's record is the generated wire's, byte for byte.
func TestAReceiptIsDigestedAsTheWireSpellsIt(t *testing.T) {
	binding := domain.Binding{BuildID: escaped, ProfileID: "profile", BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "18446744073709551615"}
	execution := domain.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "2", ParticipantID: "participant", TurnID: "turn", Generation: "3"}
	wireExecution := wire.ComputerConnectorExecution{OwnerId: "owner", SessionId: "session", TaskId: "task", TaskEpoch: "2", ParticipantId: "participant", TurnId: "turn", Generation: "3"}
	receipt := domain.VerificationReceipt{Binding: binding, Execution: execution, ChallengeSHA256: "challenge", WorkspaceID: "work", CallIDSHA256: "call", EntryCount: 4294967295, Truncated: true}
	catalogue := domain.CatalogueReceipt{Binding: binding, Execution: execution, ChallengeSHA256: "challenge", CallIDSHA256: "call", WorkspaceCount: 4294967295}
	for _, test := range []struct {
		record, wire any
		digest       func() (string, error)
	}{
		{receiptOf(receipt), wire.ComputerConnectorVerificationReceipt{Binding: bindingToWire(binding), Execution: wireExecution, ChallengeSha256: "challenge",
			WorkspaceId: "work", CallIdSha256: "call", EntryCount: 4294967295, Truncated: true}, func() (string, error) { return Digest{}.ReceiptDigest(receipt) }},
		{receiptOf(domain.VerificationReceipt{}), wire.ComputerConnectorVerificationReceipt{}, func() (string, error) { return Digest{}.ReceiptDigest(domain.VerificationReceipt{}) }},
		{catalogueReceiptOf(catalogue), wire.ComputerConnectorCatalogueVerificationReceipt{Binding: bindingToWire(binding), Execution: wireExecution, ChallengeSha256: "challenge",
			CallIdSha256: "call", WorkspaceCount: 4294967295}, func() (string, error) { return Digest{}.CatalogueReceiptDigest(catalogue) }},
		{catalogueReceiptOf(domain.CatalogueReceipt{}), wire.ComputerConnectorCatalogueVerificationReceipt{}, func() (string, error) { return Digest{}.CatalogueReceiptDigest(domain.CatalogueReceipt{}) }},
	} {
		want := text(t, test.wire)
		if got := text(t, test.record); got != want {
			t.Fatalf("record %s\nwire %s", got, want)
		}
		if got, err := test.digest(); err != nil || got != sumOf(want) {
			t.Fatal(got, err)
		}
	}
}

// The proof digest covers exactly these bytes, byte arrays as number lists.
func TestProofDigestInputBytes(t *testing.T) {
	const want = `{"Host":{"ProfileID":"profile","BackendGeneration":"backend","BuildID":"build","RuntimeID":"runtime","LaunchDigest":"launch","ConnectorGeneration":18446744073709551615},"Binding":{"OwnerID":"owner","SessionID":"session","TaskID":"a\u003cb\u003e\u0026c\u2028ж","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn"},"ChallengeDigest":[1,2,255,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"WorkspaceID":"work","CallID":"call","EntryCount":4294967295,"Truncated":true,"Catalogue":false}`
	proof := capability.ConnectorVerification{
		Host:            repo.ConnectorHost{ProfileID: "profile", BackendGeneration: "backend", BuildID: "build", RuntimeID: "runtime", LaunchDigest: "launch", ConnectorGeneration: 18446744073709551615},
		Binding:         peerport.TaskBinding{Identity: authority.Identity{OwnerID: "owner", SessionID: "session", TaskID: "a<b>&c\u2028ж", TaskEpoch: 9007199254740993}, ParticipantID: "participant", TurnID: "turn"},
		ChallengeDigest: [32]byte{1, 2, 255}, WorkspaceID: "work", CallID: "call", EntryCount: 4294967295, Truncated: true,
	}
	digests := func(proof capability.ConnectorVerification, want string) {
		t.Helper()
		sum := sha256.Sum256([]byte(want))
		if got, err := (Digest{}).ProofDigest(proof); err != nil || got != hex.EncodeToString(sum[:]) {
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
