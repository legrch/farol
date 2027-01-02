package journal

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"
)

const a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
const b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
const id1 = "11111111-1111-4111-8111-111111111111"
const id2 = "22222222-2222-4222-8222-222222222222"
const boot1 = "33333333-3333-4333-8333-333333333333"
const boot2 = "44444444-4444-4444-8444-444444444444"

var good = Request{
	OperationID:        id1,
	RequestDigest:      a,
	ConsentDigest:      b,
	ProfileID:          "profile",
	OwnerID:            "owner",
	ComputerID:         "computer",
	WorkspaceID:        "workspace",
	Root:               "/Users/example",
	ExpectedRevision:   "4",
	ExpectedGeneration: "2",
	BootUUID:           boot1,
	HostLifetimeID:     "runtime",
}
var receipt = Receipt{
	EffectID: "effect-a",
	Digest:   a,
}

var stored = []Phase{Intent, Prepared, WithdrawIntent, WithdrawAcknowledged, SettingsIntent, SettingsAcknowledged, PublishIntent, PublishAcknowledged, CloseIntent, CloseAcknowledged, Committed}

// entry is the record an earlier version stored for request at phase.
func entry(request Request, phase Phase) Entry {
	e := Entry{
		Request: request,
		Phase:   phase,
	}
	receipts := []*Receipt{&e.Native, &e.Withdraw, &e.WithdrawAck, &e.Settings, &e.SettingsAck, &e.Publication, &e.PublicationAck, &e.Cleanup, &e.CleanupAck}
	for i := range slices.Index(stored, phase) {
		if i < len(receipts) {
			*receipts[i] = receipt
		}
	}
	if phase == Refused {
		e.CleanupAck = receipt
	}
	if phase == Committed || phase == Refused {
		e.Certificate = &Certificate{
			Kind:          phase,
			RequestDigest: request.RequestDigest,
			ConsentDigest: request.ConsentDigest,
			Settings:      e.SettingsAck,
			Publication:   e.PublicationAck,
			Cleanup:       e.CleanupAck,
		}
	}
	return e
}

func holding(entries ...Entry) Journal { return Journal{Entries: entries} }

func TestKnownCancellationBeforeWithdrawalRequiresCleanupCertificate(t *testing.T) {
	refused := holding(entry(good, Refused))
	if !refused.Valid() || refused.Unresolved() {
		t.Fatal("known refusal")
	}
	missing := refused.Clone()
	missing.Entries[0].CleanupAck = Receipt{}
	if missing.Valid() {
		t.Fatal("missing cleanup")
	}
	late := refused.Clone()
	late.Entries[0].Native, late.Entries[0].Withdraw = receipt, receipt
	if late.Valid() {
		t.Fatal("post-intent refused")
	}
}
func TestDifferentBootRecoveryRetainsOriginalUnknown(t *testing.T) {
	next := good
	next.OperationID = id2
	next.RequestDigest = b
	next.BootUUID = boot2
	next.RecoveryParent = id1
	if !holding(entry(good, Intent), entry(next, Intent)).Valid() {
		t.Fatal("pending recovery refused")
	}
	sameBoot := next
	sameBoot.BootUUID = boot1
	if holding(entry(good, Intent), entry(sameBoot, Intent)).Valid() {
		t.Fatal("same boot recovery")
	}
	discharged := entry(good, Intent)
	discharged.DischargedBy = id2
	j := holding(discharged, entry(next, Committed))
	if !j.Valid() || j.Unresolved() {
		t.Fatal("discharge")
	}
	if holding(entry(good, Intent), entry(next, Committed)).Valid() {
		t.Fatal("committed recovery without discharge accepted")
	}
	broken := j.Clone()
	broken.Entries[0].DischargedBy = "invalid"
	if broken.Valid() {
		t.Fatal("malformed discharge accepted")
	}
}
func TestCapacityAndMalformedJournal(t *testing.T) {
	if !(Journal{Entries: []Entry{}}).Valid() || (Journal{}).Valid() {
		t.Fatal("empty journal")
	}
	full := Journal{Entries: []Entry{}}
	for i := range maxEntries + 1 {
		request := good
		request.OperationID = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
		full.Entries = append(full.Entries, entry(request, Refused))
		if full.Valid() != (i < maxEntries) {
			t.Fatal("capacity at", i)
		}
	}
	if holding(entry(Request{}, Intent)).Valid() {
		t.Fatal("invalid intent")
	}
	j := holding(entry(good, Committed))
	if !j.Valid() {
		t.Fatal("committed refused")
	}
	wrong := j.Clone()
	wrong.Entries[0].Certificate.Publication = Receipt{}
	if wrong.Valid() {
		t.Fatal("missing publication receipt accepted")
	}
	wrong = j.Clone()
	wrong.Entries[0].Phase = Intent
	if wrong.Valid() {
		t.Fatal("terminal certificate on intent accepted")
	}
}

func TestEffectAckMustNameOriginalIntentAndMayDifferInDigest(t *testing.T) {
	j := holding(entry(good, WithdrawAcknowledged))
	j.Entries[0].WithdrawAck.Digest = b
	if !j.Valid() {
		t.Fatal("lost intent/ACK separation")
	}
	j.Entries[0].WithdrawAck.EffectID = "different"
	if j.Valid() {
		t.Fatal("accepted foreign ACK")
	}
}

func TestStrictReaderRejectsFutureReceiptsAndParallelUnknown(t *testing.T) {
	base := holding(entry(good, Intent))
	future := base.Clone()
	future.Entries[0].PublicationAck = receipt
	if future.Valid() {
		t.Fatal("future publish ACK bypassed prior intents")
	}
	future = base.Clone()
	future.Entries[0].Native = receipt
	if future.Valid() {
		t.Fatal("native proof appeared before prepared")
	}
	second := good
	second.OperationID = id2
	second.RequestDigest = b
	concurrent := base.Clone()
	concurrent.Entries = append(concurrent.Entries, Entry{
		Request: second,
		Phase:   Intent,
	})
	if concurrent.Valid() {
		t.Fatal("two unrelated live operations accepted")
	}
}

func TestTransitionRootMustBeCanonicalAndNoControlCharacters(t *testing.T) {
	for _, root := range []string{"/Users//test", "/Users/../test", "/Users/./test", "/Users/test/", "/Users/\\test", "/Users/test\nsecret"} {
		req := good
		req.Root = root
		if validRequest(req) {
			t.Fatalf("accepted ambiguous root %q", root)
		}
	}
}

func TestStrictReaderRejectsMismatchedAckIdentities(t *testing.T) {
	for _, phase := range []Phase{WithdrawAcknowledged, SettingsAcknowledged, PublishAcknowledged, CloseAcknowledged} {
		bad := holding(entry(good, phase))
		if !bad.Valid() {
			t.Fatal("stored phase refused", phase)
		}
		switch phase {
		case WithdrawAcknowledged:
			bad.Entries[0].WithdrawAck.EffectID = "foreign"
		case SettingsAcknowledged:
			bad.Entries[0].SettingsAck.EffectID = "foreign"
		case PublishAcknowledged:
			bad.Entries[0].PublicationAck.EffectID = "foreign"
		case CloseAcknowledged:
			bad.Entries[0].CleanupAck.EffectID = "foreign"
		}
		if bad.Valid() {
			t.Errorf("accepted mismatched %s", phase)
		}
	}
	j := holding(entry(good, Committed))
	j.Entries[0].WithdrawAck.EffectID = "foreign"
	if j.Valid() {
		t.Error("accepted mismatched committed withdrawal ACK")
	}
}

// The transition records the access journal stores. An omitempty tag on a
// struct omits nothing, so an empty receipt is written in full.
func TestJournalGoldenBytes(t *testing.T) {
	request := good
	request.Root = "/Users/a<b>&c\u2028ж"
	request.ExpectedRevision = "18446744073709551615"
	recovery := request
	recovery.OperationID, recovery.RecoveryParent = id2, id1
	other := func(n string) Receipt {
		return Receipt{
			EffectID: n,
			Digest:   a,
		}
	}
	link := AdmissionLink{
		ParentOperationID:  "parent",
		CertificateDigest:  a,
		Mode:               "legacy-confirm",
		ChildIntentDigest:  b,
		FullRequestDigest:  a,
		SettingsRevision:   "4",
		SettingsGeneration: "2",
		SettingsDigest:     b,
	}
	full := Entry{
		Request:        recovery,
		Parent:         &link,
		Phase:          Committed,
		Native:         other("native"),
		Withdraw:       other("withdraw"),
		WithdrawAck:    other("withdraw-ack"),
		Settings:       other("settings"),
		SettingsAck:    other("settings-ack"),
		Publication:    other("publish"),
		PublicationAck: other("publish-ack"),
		Cleanup:        other("close"),
		CleanupAck:     other("close-ack"),
		Certificate: &Certificate{
			Kind:          Committed,
			RequestDigest: a,
			ConsentDigest: b,
			Settings:      other("settings-ack"),
			Publication:   other("publish-ack"),
			Cleanup:       other("close-ack"),
		},
		DischargedBy: id2,
	}
	for _, tc := range []struct {
		name  string
		value Journal
		want  string
	}{
		{"JournalNil", Journal{}, `{"entries":null}`},
		{"JournalEmpty", Journal{Entries: []Entry{}}, `{"entries":[]}`},
		{"JournalFull", Journal{Entries: []Entry{{
			Request: request,
			Phase:   Intent,
		}, full}}, `{"entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"profile","ownerId":"owner","computerId":"computer","workspaceId":"workspace","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"runtime","recoveryParent":"11111111-1111-4111-8111-111111111111"},"parent":{"parentOperationId":"parent","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"4","settingsGeneration":"2","settingsDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close-ack","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},"dischargedBy":"22222222-2222-4222-8222-222222222222"}]}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read Journal
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
