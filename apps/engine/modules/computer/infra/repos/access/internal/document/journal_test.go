package document

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/tests/support/journalfixture"
)

var testBinding = Binding{
	ProfileID:  "disposable-profile",
	OwnerID:    "owner",
	ComputerID: "computer",
}

// storedJournal is one testdata file, the bytes stored for testBinding.
func storedJournal(t *testing.T, name string) []byte {
	t.Helper()
	return journalfixture.Read(t, "testdata", name)
}

// The complete stored WAL, schema 1 and the linked schema 2: binding, entries
// and the trailing newline.
func TestJournalDocumentGoldenBytes(t *testing.T) {
	const one, two = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}]}` + "\n", `{"schema":2,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"parent":{"parentOperationId":"44444444-4444-4444-8444-444444444444","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"18446744073709551615","settingsGeneration":"2","settingsDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}}]}` + "\n"
	digest := strings.Repeat("a", 64)
	receipt := func(effect string) journal.Receipt {
		return journal.Receipt{
			EffectID: effect,
			Digest:   digest,
		}
	}
	request := journal.Request{
		OperationID:        "11111111-1111-4111-8111-111111111111",
		RequestDigest:      digest,
		ConsentDigest:      strings.Repeat("b", 64),
		ProfileID:          testBinding.ProfileID,
		OwnerID:            testBinding.OwnerID,
		ComputerID:         testBinding.ComputerID,
		WorkspaceID:        "work",
		Root:               "/Users/a<b>&c\u2028ж",
		ExpectedRevision:   "18446744073709551615",
		ExpectedGeneration: "2",
		BootUUID:           "33333333-3333-4333-8333-333333333333",
		HostLifetimeID:     "host",
	}
	committed := journal.Entry{
		Request:        request,
		Phase:          journal.Committed,
		Native:         receipt("native"),
		Withdraw:       receipt("withdraw"),
		WithdrawAck:    receipt("withdraw"),
		Settings:       receipt("settings"),
		SettingsAck:    receipt("settings"),
		Publication:    receipt("publish"),
		PublicationAck: receipt("publish"),
		Cleanup:        receipt("close"),
		CleanupAck:     receipt("close"),
		Certificate: &journal.Certificate{
			Kind:          journal.Committed,
			RequestDigest: digest,
			ConsentDigest: request.ConsentDigest,
			Settings:      receipt("settings"),
			Publication:   receipt("publish"),
			Cleanup:       receipt("close"),
		},
	}
	child := request
	child.OperationID = "22222222-2222-4222-8222-222222222222"
	link := journal.AdmissionLink{
		ParentOperationID:  "44444444-4444-4444-8444-444444444444",
		CertificateDigest:  digest,
		Mode:               "legacy-confirm",
		ChildIntentDigest:  digest,
		FullRequestDigest:  digest,
		SettingsRevision:   child.ExpectedRevision,
		SettingsGeneration: child.ExpectedGeneration,
		SettingsDigest:     digest,
	}
	for name, tc := range map[string]struct {
		value journal.Journal
		want  string
	}{
		"DocOne": {journal.Journal{Entries: []journal.Entry{committed}}, one},
		"DocTwo": {journal.Journal{Entries: []journal.Entry{committed, {
			Request: child,
			Parent:  &link,
			Phase:   journal.Intent,
		}}}, two},
	} {
		got, err := encodeJournal(testBinding, tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %q %v", name, got, err)
		}
		read, err := DecodeJournal(testBinding, []byte(tc.want))
		if err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Fatal(name, "stored document no longer decodes", err)
		}
		if again, err := encodeJournal(testBinding, read); err != nil || string(again) != tc.want {
			t.Fatal(name, "changed bytes on rewrite", err)
		}
	}
}

func TestTransitionPhaseBytes(t *testing.T) {
	sums := map[string]string{
		"close-ack":        "6160cd9e93f15c4525945e45491119f82b68069d66bc96ae4dcb1b529a7903df",
		"close-intent":     "cda011be98685f3abb486a46bd9fcd0f7e34be7f4f9b4472ffeba541d310ae6f",
		"committed":        "433e93103025615ce460146ac7e42f5479868c0464ece46940ccfe8065be992a",
		"discharged":       "da6dc19bd03a8774dd561f15a7c67b9ed7e2b7b9c4c4330b13e040fceacb8b15",
		"intent":           "620775ca701a8502a40560fe1a5057bf1dc7cedfe527fbe457c43d29e49c5b2b",
		"linked-committed": "36c27cd5f374f3d7707f906c846dec6fe1109fb8cc6424bc4690cb1ed8177a1e",
		"linked-refused":   "f5b052afadb1c34021310b10e19b721e9a22ee0ab9c6f80329b068350e39eb93",
		"linked":           "2fee1486cd170476381d03d2998241e54a3f25c33932b8ea0717ab8f78ad7582",
		"prepared":         "c3fa4c1b75fb60e21f8aec9b97c990454f43a9255e5ab04ec770627209948aed",
		"publish-ack":      "d1f175c920e4b5cb9c1159c380f184e8bdb4875ecefe95d6bec7341f478ffbbe",
		"publish-intent":   "c7c6a5ecce3d1de2ae05c9bdb35ecacd710722e312be2fca6c2a5232419d124c",
		"recovery-pending": "1b78339330a82af91d5dcee3de9d31b46bdb6dfaf791cd211b3e5c6615779300",
		"refused-intent":   "1e528ded0593841ab3bd6d7d0eba3adba47d9c411f889027f41622e3c87c8f76",
		"refused-prepared": "36ef13421455a215f888d8d7e8eebbeb9c6678d5da5c56a25ff6f325bfdcae52",
		"settings-ack":     "c6605a03ca1f63716017d71f3fc26cc203702fec16a3d728ea71763d245f445a",
		"settings-intent":  "84ffe5c2d6cf818ea04cb2a327f46819498f117136b4be679802fcc52c0f31f5",
		"withdraw-ack":     "b18c5c3e4e6fc6b314e33432ac9bd23e06b04d8c44c705d822267c9f3547674d",
		"withdraw-intent":  "4c9fb940883580fa37d73e5ab75ba67ed8b198f24a04a45c76186a66aa521653",
	}
	for _, row := range journalfixture.Rows {
		t.Run(row.Name, func(t *testing.T) {
			want := storedJournal(t, row.Name)
			value, err := DecodeJournal(testBinding, want)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := encodeJournal(testBinding, value)
			if err != nil || !bytes.Equal(raw, want) || fmt.Sprintf("%x", sha256.Sum256(raw)) != sums[row.Name] {
				t.Fatalf("changed journal %q %x %v", raw, sha256.Sum256(raw), err)
			}
		})
	}
}

// An empty receipt is a value struct. Its omitempty tag still writes both fields.
func TestJournalGoldenBytes(t *testing.T) {
	const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const id1 = "11111111-1111-4111-8111-111111111111"
	const id2 = "22222222-2222-4222-8222-222222222222"
	const boot1 = "33333333-3333-4333-8333-333333333333"
	request := journal.Request{
		OperationID:        id1,
		RequestDigest:      a,
		ConsentDigest:      b,
		ProfileID:          "profile",
		OwnerID:            "owner",
		ComputerID:         "computer",
		WorkspaceID:        "workspace",
		Root:               "/Users/a<b>&c\u2028ж",
		ExpectedRevision:   "18446744073709551615",
		ExpectedGeneration: "2",
		BootUUID:           boot1,
		HostLifetimeID:     "runtime",
	}
	recovery := request
	recovery.OperationID, recovery.RecoveryParent = id2, id1
	other := func(n string) journal.Receipt {
		return journal.Receipt{
			EffectID: n,
			Digest:   a,
		}
	}
	link := journal.AdmissionLink{
		ParentOperationID:  "parent",
		CertificateDigest:  a,
		Mode:               "legacy-confirm",
		ChildIntentDigest:  b,
		FullRequestDigest:  a,
		SettingsRevision:   "4",
		SettingsGeneration: "2",
		SettingsDigest:     b,
	}
	full := journal.Entry{
		Request:        recovery,
		Parent:         &link,
		Phase:          journal.Committed,
		Native:         other("native"),
		Withdraw:       other("withdraw"),
		WithdrawAck:    other("withdraw-ack"),
		Settings:       other("settings"),
		SettingsAck:    other("settings-ack"),
		Publication:    other("publish"),
		PublicationAck: other("publish-ack"),
		Cleanup:        other("close"),
		CleanupAck:     other("close-ack"),
		Certificate: &journal.Certificate{
			Kind:          journal.Committed,
			RequestDigest: a,
			ConsentDigest: b,
			Settings:      other("settings-ack"),
			Publication:   other("publish-ack"),
			Cleanup:       other("close-ack"),
		},
		DischargedBy: id2,
	}
	type body struct {
		Entries []entryRow `json:"entries"`
	}
	for _, tc := range []struct {
		name  string
		value journal.Journal
		want  string
	}{
		{"JournalNil", journal.Journal{}, `{"entries":null}`},
		{"JournalEmpty", journal.Journal{Entries: []journal.Entry{}}, `{"entries":[]}`},
		{"JournalFull", journal.Journal{Entries: []journal.Entry{{
			Request: request,
			Phase:   journal.Intent,
		}, full}}, `{"entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime","recoveryParent":"11111111-1111-4111-8111-111111111111"},"parent":{"parentOperationId":"parent","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"4","settingsGeneration":"2","settingsDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},"dischargedBy":"22222222-2222-4222-8222-222222222222"}]}`},
	} {
		got, err := json.Marshal(body{Entries: entryRows(tc.value.Entries)})
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read body
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(journalEntries(read.Entries), tc.value.Entries) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}

func TestDecodeJournalRejectsForeignAckIdentities(t *testing.T) {
	check := func(value journal.Journal) {
		t.Helper()
		for _, field := range []string{"withdraw", "settings", "publication", "cleanup"} {
			bad := value.Clone()
			e := &bad.Entries[0]
			switch field {
			case "withdraw":
				e.WithdrawAck.EffectID = "foreign"
			case "settings":
				e.SettingsAck.EffectID = "foreign"
				if e.Certificate != nil {
					e.Certificate.Settings = e.SettingsAck
				}
			case "publication":
				e.PublicationAck.EffectID = "foreign"
				if e.Certificate != nil {
					e.Certificate.Publication = e.PublicationAck
				}
			case "cleanup":
				e.CleanupAck.EffectID = "foreign"
				if e.Certificate != nil {
					e.Certificate.Cleanup = e.CleanupAck
				}
			}
			raw, err := json.Marshal(journalRow{
				Schema:     1,
				ProfileID:  testBinding.ProfileID,
				OwnerID:    testBinding.OwnerID,
				ComputerID: testBinding.ComputerID,
				Entries:    entryRows(bad.Entries),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeJournal(testBinding, append(raw, '\n')); err == nil {
				t.Errorf("accepted canonical foreign %s ACK at %s", field, e.Phase)
			}
		}
	}
	for _, name := range []string{"prepared", "withdraw-intent", "withdraw-ack", "settings-intent", "settings-ack", "publish-intent", "publish-ack", "close-intent", "close-ack", "committed"} {
		value, err := DecodeJournal(testBinding, storedJournal(t, name))
		if err != nil {
			t.Fatal(name, err)
		}
		check(value)
	}
}
