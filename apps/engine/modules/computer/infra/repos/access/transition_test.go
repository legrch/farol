package access

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	transition "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

var transitionIntent = transition.Request{
	OperationID:   "11111111-1111-4111-8111-111111111111",
	RequestDigest: strings.Repeat("a", 64), ConsentDigest: strings.Repeat("b", 64),
	ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID,
	WorkspaceID: "workspace", Root: "/Users/example", ExpectedRevision: "4", ExpectedGeneration: "3",
	BootUUID: "33333333-3333-4333-8333-333333333333", HostLifetimeID: "host-lifetime",
}
var transitionProof = transition.Receipt{EffectID: "native-1", Digest: strings.Repeat("c", 64)}

func TestNoStoredTransitionRestrictsNothing(t *testing.T) {
	f := fixtureState(t)
	if state, err := f.store.TransitionStatus(context.Background()); err != nil || state.Present || state.Restricted {
		t.Fatal("absent journal restricted", err)
	}
}

// linkTransition lays the child that names a finished Stop as its parent, as an
// earlier version stored it, waiting or refused, and opens the Store again.
func linkTransition(t *testing.T, f stateFixture, child transition.Request, parentID string, phase transition.Phase) (*Store, transition.AdmissionLink) {
	t.Helper()
	parent, found := f.store.stops.Find(parentID)
	if !found {
		t.Fatal("no such Stop", parentID)
	}
	link := transition.AdmissionLink{
		ParentOperationID: parentID, CertificateDigest: strings.Repeat("9", 64),
		Mode: parent.Request.ChildMode, ChildIntentDigest: parent.Request.ChildIntentDigest,
		FullRequestDigest: child.RequestDigest, SettingsRevision: parent.SettingsAck.Revision,
		SettingsGeneration: parent.SettingsAck.ComputerGeneration, SettingsDigest: parent.SettingsAck.DocumentDigest,
	}
	entry := transition.Entry{Request: child, Parent: &link, Phase: phase}
	if phase == transition.Refused {
		entry.CleanupAck = transitionProof
		entry.Certificate = &transition.Certificate{Kind: phase, RequestDigest: child.RequestDigest, ConsentDigest: child.ConsentDigest, Cleanup: transitionProof}
	}
	raw, err := encodeJournal(f.store.binding, transition.Journal{Entries: []transition.Entry{entry}})
	if err != nil {
		t.Fatal(err)
	}
	layJournal(t, f, raw, true)
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, link
}

// The lost acknowledgement of a withdrawal: the protected approval is unchanged
// and the recorded operation still restricts.
func TestContinuityRestartLostAckCannotAdmitSecondWithIdenticalProtectedBytes(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	revision, protected := f.store.current.Revision, f.store.digest
	reopened := openLaid(t, f, "withdraw-intent")
	observed, err := reopened.TransitionStatus(ctx)
	if err != nil || !observed.Restricted || observed.Delivery != "not_recorded" || observed.Journal.Entries[0].Phase != transition.WithdrawIntent {
		t.Fatal("lost original receipt", err)
	}
	if reopened.current.Revision != revision || reopened.digest != protected {
		t.Fatal("visible approval changed unexpectedly")
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("restart bypassed unresolved original")
	}
}

func TestDecodeJournalRejectsForeignAckIdentities(t *testing.T) {
	check := func(value transition.Journal) {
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
			raw, err := json.Marshal(journalDocument{Schema: 1, ProfileID: testBinding.ProfileID, OwnerID: testBinding.OwnerID, ComputerID: testBinding.ComputerID, Entries: bad.Entries})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := decodeJournal(testBinding, append(raw, '\n')); err == nil {
				t.Errorf("accepted canonical foreign %s ACK at %s", field, e.Phase)
			}
		}
	}
	for _, name := range []string{"prepared", "withdraw-intent", "withdraw-ack", "settings-intent", "settings-ack", "publish-intent", "publish-ack", "close-intent", "close-ack", "committed"} {
		value, err := decodeJournal(testBinding, storedJournal(t, name))
		if err != nil {
			t.Fatal(name, err)
		}
		check(value)
	}
}
