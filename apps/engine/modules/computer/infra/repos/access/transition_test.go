package access

import (
	"context"
	"encoding/json"
	"errors"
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

func TestContinuityFirstIntentDurableBeforeHandlesAndRestoreFences(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if state, e := f.store.TransitionStatus(ctx); e != nil || state.Present || state.Restricted {
		t.Fatal("legacy changed", e)
	}
	accepted, first, e := f.store.BeginTransition(ctx, transitionIntent)
	if e != nil || !first || accepted.Phase != transition.Intent {
		t.Fatal("first WAL", e)
	}
	if _, e = f.store.Status(ctx); e == nil {
		t.Fatal("current authority exposed during durable intent")
	}
	if e = f.store.AdvanceTransition(ctx, transitionIntent.OperationID, transition.WithdrawIntent, transitionProof); e == nil {
		t.Fatal("withdraw without native preparation")
	}
	existing, again, e := f.store.BeginTransition(ctx, transitionIntent)
	if e != nil || again || existing.Phase != transition.Intent {
		t.Fatal("duplicate dispatched", e)
	}
	restored := restored(t, f)
	observed, e := restored.TransitionStatus(ctx)
	if e != nil || !observed.Present || !observed.Restricted || len(observed.Journal.Entries) != 1 || observed.Delivery != "not_recorded" {
		t.Fatal("lost original after restart", e)
	}
	if _, e = restored.Status(ctx); e == nil {
		t.Fatal("restart bypassed pending WAL")
	}
}
func TestContinuityUnknownBeforeFirstIntentCannotDispatchLater(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	f.store.disk.syncDirectory = func(int) error { return errors.New("disposable sync fault") }
	if _, first, e := f.store.BeginTransition(ctx, transitionIntent); e == nil || first {
		t.Fatal("unknown first intent granted admission")
	}
	if _, _, e := f.store.BeginTransition(ctx, transitionIntent); e == nil {
		t.Fatal("poisoned owner retried uncertain intent")
	}
}

// storeTransitions installs a journal as an earlier version wrote it. No
// production code certifies or links a transition; the Store still reads both.
func storeTransitions(t *testing.T, s *Store, next transition.Journal, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encodeJournal(s.binding, next)
	if err != nil {
		t.Fatal(err)
	}
	if s.journalPresent {
		err = s.disk.updateJournal(raw, s.journalDigest)
	} else {
		err = s.disk.beginJournal(raw)
	}
	if err != nil {
		t.Fatal(err)
	}
	s.journal, s.journalDigest, s.journalPresent = next, digest(raw), true
}

func certifyTransition(t *testing.T, s *Store, id string, kind transition.Phase) {
	t.Helper()
	next, err := s.journal.Certify(id, kind, transitionProof)
	storeTransitions(t, s, next, err)
}

// linkTransition stores the child that names a finished Stop as its parent.
func linkTransition(t *testing.T, s *Store, child transition.Request, parentID string) transition.AdmissionLink {
	t.Helper()
	parent, found := s.stops.Find(parentID)
	if !found {
		t.Fatal("no such Stop", parentID)
	}
	link := transition.AdmissionLink{
		ParentOperationID: parentID, CertificateDigest: strings.Repeat("9", 64),
		Mode: parent.Request.ChildMode, ChildIntentDigest: parent.Request.ChildIntentDigest,
		FullRequestDigest: child.RequestDigest, SettingsRevision: parent.SettingsAck.Revision,
		SettingsGeneration: parent.SettingsAck.ComputerGeneration, SettingsDigest: parent.SettingsAck.DocumentDigest,
	}
	next, err := s.journal.BeginLinked(child, link)
	storeTransitions(t, s, next, err)
	return link
}

func TestContinuityKnownRefusalDoesNotRenewAnyApproval(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	if _, _, e := f.store.BeginTransition(ctx, transitionIntent); e != nil {
		t.Fatal(e)
	}
	certifyTransition(t, f.store, transitionIntent.OperationID, transition.Refused)
	if s, e := f.store.TransitionStatus(ctx); e != nil || s.Restricted {
		t.Fatal("known refusal held fence", e)
	}
	if v, e := f.store.Status(ctx); e != nil || v.ApprovalPresent {
		t.Fatal("refusal synthesized approval", e)
	}
}

// A completed WAL certificate alone is not a current startup qualification.
// This source proposal intentionally has NO activation method or RPC.
func TestContinuityCommittedCertificateStillCannotActivateStore(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	r := transitionIntent
	if _, _, err := f.store.BeginTransition(ctx, r); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []transition.Phase{transition.Prepared, transition.WithdrawIntent, transition.WithdrawAcknowledged, transition.SettingsIntent, transition.SettingsAcknowledged, transition.PublishIntent, transition.PublishAcknowledged, transition.CloseIntent, transition.CloseAcknowledged} {
		if err := f.store.AdvanceTransition(ctx, r.OperationID, phase, transitionProof); err != nil {
			t.Fatal(phase, err)
		}
	}
	certifyTransition(t, f.store, r.OperationID, transition.Committed)
	if _, err := f.store.Status(ctx); err == nil {
		t.Fatal("logical certificate activated old persisted approval")
	}
	state, err := f.store.TransitionStatus(ctx)
	if err != nil || !state.Restricted || state.Delivery != "not_recorded" {
		t.Fatal("lost activation fence", err)
	}
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("restart blessed historical certificate")
	}
}

// This is an ACTUAL durable Go WAL/restart regression, not a synthetic TS
// boolean or a restarted one-shot sequencer. The first operation remains
// pending even when the protected Settings/approval snapshot has not changed.
// It covers the post-WAL crash/lost-ACK boundary; pre-WAL stopped-Settings
// custody belongs to its separate lifecycle owner and is not proved here.
func TestContinuityRestartLostAckCannotAdmitSecondWithIdenticalProtectedBytes(t *testing.T) {
	f := fixtureState(t)
	ctx := context.Background()
	approve(t, f)
	r := transitionIntent
	r.WorkspaceID = "work"
	r.Root = f.workspace
	originalRevision := f.store.current.Revision
	originalDigest := f.store.digest
	if _, admitted, err := f.store.BeginTransition(ctx, r); err != nil || !admitted {
		t.Fatal("original intent", err)
	}
	if err := f.store.AdvanceTransition(ctx, r.OperationID, transition.Prepared, transitionProof); err != nil {
		t.Fatal(err)
	}
	if err := f.store.AdvanceTransition(ctx, r.OperationID, transition.WithdrawIntent, transitionProof); err != nil {
		t.Fatal(err)
	}
	// The withdrawal response was lost. Caller has no matching ACK. A new
	// process must observe only the old original transition and not attempt a
	// second normal stop/withdraw or grant renewal despite identical Settings.
	reopened := restored(t, f)
	observed, err := reopened.TransitionStatus(ctx)
	if err != nil || !observed.Restricted || observed.Delivery != "not_recorded" || observed.Journal.Entries[0].Phase != transition.WithdrawIntent {
		t.Fatal("lost original receipt", err)
	}
	if reopened.current.Revision != originalRevision || reopened.digest != originalDigest {
		t.Fatal("visible approval changed unexpectedly")
	}
	second := r
	second.OperationID = "22222222-2222-4222-8222-222222222222"
	if _, admitted, err := reopened.BeginTransition(ctx, second); err == nil || admitted {
		t.Fatal("second UUID admitted after original lost ACK", err)
	}
	repeat, admitted, err := reopened.BeginTransition(ctx, r)
	if err != nil || admitted || repeat.Phase != transition.WithdrawIntent {
		t.Fatal("repeat of original tried effect again", err)
	}
	if _, err := reopened.Status(ctx); err == nil {
		t.Fatal("restart bypassed unresolved original")
	}
}

func TestDecodeJournalRejectsForeignAckIdentities(t *testing.T) {
	value, err := (transition.Journal{Entries: []transition.Entry{}}).Begin(transitionIntent)
	if err != nil {
		t.Fatal(err)
	}
	phases := []transition.Phase{transition.Prepared, transition.WithdrawIntent, transition.WithdrawAcknowledged, transition.SettingsIntent, transition.SettingsAcknowledged, transition.PublishIntent, transition.PublishAcknowledged, transition.CloseIntent, transition.CloseAcknowledged}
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
	for _, phase := range phases {
		value, err = value.Advance(transitionIntent.OperationID, phase, transitionProof)
		if err != nil {
			t.Fatal(err)
		}
	}
	check(value)
	value, err = value.Certify(transitionIntent.OperationID, transition.Committed, transitionProof)
	if err != nil {
		t.Fatal(err)
	}
	check(value)
}
