package access

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	transition "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestContinuityWALRemovalCorruptionCannotResumeLegacyApproval(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if _, _, e := f.store.BeginTransition(ctx, transitionIntent); e != nil {
		t.Fatal(e)
	}
	if e := f.store.Close(); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(filepath.Join(f.root, transitionName)); e != nil {
		t.Fatal(e)
	}
	if s, e := Open(f.root, testBinding, f.clock); e == nil {
		s.Close()
		t.Fatal("missing WAL erased fence")
	}
}

// The complete stored WAL, schema 1 and the linked schema 2: binding, entries
// and the trailing newline.
func TestJournalDocumentGoldenBytes(t *testing.T) {
	const one, two = `{"schema":1,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}]}` + "\n", `{"schema":2,"profileId":"disposable-profile","ownerId":"owner","computerId":"computer","entries":[{"request":{"operationId":"11111111-1111-4111-8111-111111111111","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"phase":"committed","native":{"effectId":"native","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawIntent":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"withdrawAck":{"effectId":"withdraw","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsIntent":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"settingsAck":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishIntent":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publishAck":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeIntent":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"closeAck":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"certificate":{"kind":"committed","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","settings":{"effectId":"settings","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"publication":{"effectId":"publish","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"cleanup":{"effectId":"close","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}},{"request":{"operationId":"22222222-2222-4222-8222-222222222222","requestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","consentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","profileId":"disposable-profile","ownerId":"owner","computerId":"computer","workspaceId":"work","root":"/Users/a\u003cb\u003e\u0026c\u2028ж","expectedRevision":"18446744073709551615","expectedGeneration":"2","bootUuid":"33333333-3333-4333-8333-333333333333","hostLifetimeId":"host"},"parent":{"parentOperationId":"44444444-4444-4444-8444-444444444444","certificateDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"legacy-confirm","childIntentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","fullRequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","settingsRevision":"18446744073709551615","settingsGeneration":"2","settingsDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},"phase":"intent","native":{"effectId":"","digest":""},"withdrawIntent":{"effectId":"","digest":""},"withdrawAck":{"effectId":"","digest":""},"settingsIntent":{"effectId":"","digest":""},"settingsAck":{"effectId":"","digest":""},"publishIntent":{"effectId":"","digest":""},"publishAck":{"effectId":"","digest":""},"closeIntent":{"effectId":"","digest":""},"closeAck":{"effectId":"","digest":""}}]}` + "\n"
	digest := strings.Repeat("a", 64)
	receipt := func(effect string) transition.Receipt { return transition.Receipt{EffectID: effect, Digest: digest} }
	request := transition.Request{OperationID: "11111111-1111-4111-8111-111111111111", RequestDigest: digest, ConsentDigest: strings.Repeat("b", 64),
		ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID, WorkspaceID: "work", Root: "/Users/a<b>&c\u2028ж",
		ExpectedRevision: "18446744073709551615", ExpectedGeneration: "2", BootUUID: "33333333-3333-4333-8333-333333333333", HostLifetimeID: "host"}
	committed := transition.Entry{Request: request, Phase: transition.Committed, Native: receipt("native"), Withdraw: receipt("withdraw"), WithdrawAck: receipt("withdraw"),
		Settings: receipt("settings"), SettingsAck: receipt("settings"), Publication: receipt("publish"), PublicationAck: receipt("publish"), Cleanup: receipt("close"), CleanupAck: receipt("close"),
		Certificate: &transition.Certificate{Kind: transition.Committed, RequestDigest: digest, ConsentDigest: request.ConsentDigest, Settings: receipt("settings"), Publication: receipt("publish"), Cleanup: receipt("close")}}
	child := request
	child.OperationID = "22222222-2222-4222-8222-222222222222"
	link := transition.AdmissionLink{ParentOperationID: "44444444-4444-4444-8444-444444444444", CertificateDigest: digest, Mode: "legacy-confirm", ChildIntentDigest: digest,
		FullRequestDigest: digest, SettingsRevision: child.ExpectedRevision, SettingsGeneration: child.ExpectedGeneration, SettingsDigest: digest}
	for name, tc := range map[string]struct {
		value transition.Journal
		want  string
	}{
		"DocOne": {transition.Journal{Entries: []transition.Entry{committed}}, one},
		"DocTwo": {transition.Journal{Entries: []transition.Entry{committed, {Request: child, Parent: &link, Phase: transition.Intent}}}, two},
	} {
		got, err := encodeJournal(testBinding, tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %q %v", name, got, err)
		}
		read, err := decodeJournal(testBinding, []byte(tc.want))
		if err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Fatal(name, "stored document no longer decodes", err)
		}
		if again, err := encodeJournal(testBinding, read); err != nil || string(again) != tc.want {
			t.Fatal(name, "changed bytes on rewrite", err)
		}
	}
}
