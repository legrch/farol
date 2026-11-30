package access

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
	transition "github.com/legrch/farol/modules/computer/domain/journal"
	"golang.org/x/sys/unix"
)

const day = 24 * time.Hour

// pure builds a bare revoked participant: prunable reads only the id, the parent
// link, the revoked flag and the grant expiry.
func pure(id, parent string, expires time.Time) retainedParticipant {
	return retainedParticipant{Value: authority.Participant{ParticipantID: id, ParentParticipantID: parent, Grant: authority.Grant{Policy: authority.Policy{ExpiresAt: expires}}}, Revoked: true}
}

func unrevoked(p retainedParticipant) retainedParticipant { p.Revoked = false; return p }

// pad adds n participants that are dead by any rule, to cross the floor.
func pad(s state, n int, now time.Time) state {
	for i := range n {
		id := fmt.Sprintf("pad-%03d", i)
		s.Participants[id] = pure(id, "", now.Add(-30*day))
	}
	return s
}

func TestPrunableTakesOnlyDeadSubtreesAboveTheFloor(t *testing.T) {
	now := time.UnixMilli(1700000000000).Add(100 * day)
	cutoff := now.Add(-retentionAge)
	fresh := func(n int) state { return state{Participants: map[string]retainedParticipant{}} }
	t.Run("a small store is never touched", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor, now)
		if got := prunable(s, now); len(got) != 0 {
			t.Fatalf("pruned at the floor: %d", len(got))
		}
	})
	t.Run("above the floor every dead subtree goes", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor+1, now)
		if got := prunable(s, now); len(got) != retentionFloor+1 {
			t.Fatalf("pruned %d, want %d", len(got), retentionFloor+1)
		}
	})
	t.Run("the age is strict at seven days", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor, now)
		s.Participants["exact"] = pure("exact", "", cutoff)
		s.Participants["older"] = pure("older", "", cutoff.Add(-time.Millisecond))
		s.Participants["younger"] = pure("younger", "", cutoff.Add(time.Millisecond))
		got := prunable(s, now)
		if got["exact"] || got["younger"] || !got["older"] {
			t.Fatalf("boundary: exact=%v younger=%v older=%v", got["exact"], got["younger"], got["older"])
		}
	})
	t.Run("only revoked participants go: active, recent and expired-unrevoked stay", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor, now)
		s.Participants["live"] = unrevoked(pure("live", "", now.Add(time.Hour)))
		s.Participants["six-days"] = pure("six-days", "", now.Add(-6*day))
		s.Participants["revoked-future"] = pure("revoked-future", "", now.Add(day))
		// Execution reissues a grant from the current approval, so an expired
		// participant that was never revoked can come back and is never pruned.
		s.Participants["expired-open"] = unrevoked(pure("expired-open", "", now.Add(-90*day)))
		got := prunable(s, now)
		for _, id := range []string{"live", "six-days", "revoked-future", "expired-open"} {
			if got[id] {
				t.Fatalf("%s pruned", id)
			}
		}
		if len(got) != retentionFloor {
			t.Fatalf("pruned %d, want only the padding", len(got))
		}
	})
	t.Run("a subtree goes whole or not at all", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor, now)
		old := now.Add(-9 * day)
		for _, p := range []retainedParticipant{pure("dead-root", "", old), pure("dead-mid", "dead-root", old), pure("dead-leaf", "dead-mid", old),
			pure("mixed-root", "", old), pure("mixed-leaf", "mixed-root", now.Add(time.Hour)),
			pure("open-root", "", old), unrevoked(pure("open-leaf", "open-root", old))} {
			s.Participants[p.Value.ParticipantID] = p
		}
		got := prunable(s, now)
		if !got["dead-root"] || !got["dead-mid"] || !got["dead-leaf"] {
			t.Fatal("dead subtree kept")
		}
		if got["mixed-root"] || got["mixed-leaf"] || got["open-root"] || got["open-leaf"] {
			t.Fatal("subtree with a live or unrevoked member pruned")
		}
		for id := range got {
			if parent := s.Participants[id].Value.ParentParticipantID; parent != "" && !got[parent] {
				t.Fatalf("child %s pruned without its parent", id)
			}
		}
	})
	t.Run("a broken chain is kept rather than reasoned about", func(t *testing.T) {
		s := pad(fresh(0), retentionFloor, now)
		s.Participants["orphan"] = pure("orphan", "missing", now.Add(-30*day))
		s.Participants["loop-a"] = pure("loop-a", "loop-b", now.Add(-30*day))
		s.Participants["loop-b"] = pure("loop-b", "loop-a", now.Add(-30*day))
		got := prunable(s, now)
		if got["orphan"] || got["loop-a"] || got["loop-b"] {
			t.Fatal("pruned a broken chain")
		}
	})
}

// retentionSpec is one participant of a native snapshot fixture.
type retentionSpec struct {
	id, parent string
	expires    time.Time
	revoked    bool
	// paths gives a root an exact-path policy of that many entries (about 130
	// bytes each), to make large participants.
	paths int
}

// retentionSnapshot replaces the closed Store's bytes with a canonical snapshot
// holding specs: the same encoding this build writes, with as many participants
// as the spec asks, like a later release's or a long-lived profile's. Grants are
// derived at the minute before they expire so old expiries stay valid.
func retentionSnapshot(t *testing.T, f *stateFixture, approvalExpires time.Time, specs []retentionSpec) {
	t.Helper()
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	f.approval.ExpiresAt = approvalExpires
	approved := f.approval
	s := state{Revision: 9, Generation: approved.Generation, SeenApproval: true, Approval: &approved, Participants: map[string]retainedParticipant{}}
	for _, v := range specs {
		var p *authority.Participant
		var err error
		if v.parent == "" {
			admission := f.admission
			admission.AuthorityID = "authority-" + v.id
			admission.Policy.ExpiresAt = v.expires
			if v.paths > 0 {
				scope := authority.Scope{WorkspaceID: "work", Root: f.workspace, Mode: authority.Exact, Access: authority.ReadAccess}
				for i := range v.paths {
					scope.Paths = append(scope.Paths, fmt.Sprintf("%s/policy-entry-%03d-%s.md", f.workspace, i, "padding-padding-padding-padding"))
				}
				admission.Policy.Workspaces = []authority.Scope{scope}
			}
			var g *authority.Grant
			if g, err = authority.Derive(approved, admission, v.expires.Add(-time.Minute)); err == nil {
				p, err = authority.Create(*g, authority.ParticipantAdmission{ParticipantID: v.id, Role: authority.Main, MutationOwnership: authority.NoOwnership})
			}
		} else {
			parent := s.Participants[v.parent].Value
			p, err = authority.Delegate(parent, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: v.id, Role: authority.Critic, MutationOwnership: authority.NoOwnership}, Narrowing: &authority.Narrowing{Workspaces: []authority.Scope{{WorkspaceID: "work", Root: f.workspace, Mode: authority.Exact, Paths: []string{f.workspace + "/README.md"}, Access: authority.ReadAccess}}, Capabilities: []authority.Capability{authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands}})
		}
		if err != nil {
			t.Fatal(v.id, err)
		}
		s.Participants[v.id] = retainedParticipant{Value: *p, Revoked: v.revoked}
	}
	raw, err := marshalDocument(stateDocument(testBinding, s))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// manyParticipants is the profile the release exists for: total participants,
// mostly revoked and ended long ago, a few ended recently and a few alive.
func manyParticipants(now time.Time, total int) []retentionSpec {
	var specs []retentionSpec
	for i := range total - 6 {
		specs = append(specs, retentionSpec{id: fmt.Sprintf("old-%03d", i), expires: now.Add(-9 * day), revoked: i%10 != 0})
	}
	specs = append(specs,
		retentionSpec{id: "recent-revoked", expires: now.Add(-6 * day), revoked: true},
		retentionSpec{id: "recent-open", expires: now.Add(-6 * day)},
		retentionSpec{id: "live-a", expires: now.Add(time.Hour)},
		retentionSpec{id: "live-b", expires: now.Add(time.Hour), revoked: true},
		retentionSpec{id: "live-parent", expires: now.Add(time.Hour)},
		retentionSpec{id: "live-child", parent: "live-parent", expires: now.Add(time.Hour)})
	return specs
}

func openAt(t *testing.T, f stateFixture) *Store {
	t.Helper()
	s, err := Open(f.root, testBinding, f.clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func readState(t *testing.T, f stateFixture) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.root, stateName))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The row's required test. A profile holding 257 participants, nearly all
// revoked and ended more than 7 days ago, starts (it reads above the write bound)
// but without retention its Admit is refused, as the 256-participant wall refuses
// every growth. With Retain the start prunes, the file stays one canonical
// schema-1 snapshot the 0.5.24 reader opens, and the same Store admits again.
func TestRetainLetsAStoreAboveTheWallAdmitAgain(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 257))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	if len(store.current.Participants) != 257 || status(t, store).Revision != 9 {
		t.Fatal("fixture misread")
	}
	// The wall as it stands today: nothing prunes, so nothing is admitted.
	f.admission.Policy.ExpiresAt = now.Add(time.Minute)
	f.participant.ParticipantID = "fresh-main"
	_, err := store.Admit(context.Background(), 9, f.admission, f.participant)
	failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
	before := readState(t, f)

	res, err := store.Retain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Dropped != 225 || res.Eligible != 225 || len(store.current.Participants) != 32 || status(t, store).Revision != 10 {
		t.Fatalf("dropped=%d kept=%d revision=%d", res.Dropped, len(store.current.Participants), status(t, store).Revision)
	}
	for _, id := range []string{"recent-revoked", "recent-open", "live-a", "live-b", "live-parent", "live-child", "old-000"} {
		if _, ok := store.current.Participants[id]; !ok {
			t.Fatalf("%s pruned", id)
		}
	}
	if snapshot(t, store, "live-a").Participant == nil || snapshot(t, store, "live-child").Participant == nil || snapshot(t, store, "live-b").Participant != nil {
		t.Fatal("liveness changed")
	}
	// Same schema, only smaller; one canonical document the predecessor opens.
	after := readState(t, f)
	canonical, err := marshalDocument(stateDocument(testBinding, store.current))
	if err != nil || !bytes.Equal(canonical, after) || len(after) >= len(before) {
		t.Fatal("rewrite not canonical or not smaller", err)
	}
	if err = predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("predecessor refused the pruned snapshot", err)
	}
	if again, err := store.Retain(context.Background()); err != nil || again.Dropped != 0 || again.Eligible != 0 || status(t, store).Revision != 10 {
		t.Fatal("a pass below the floor wrote", again, err)
	}
	// The wall is gone and the next admission goes through, after a restart too.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openAt(t, f)
	if len(store.current.Participants) != 32 {
		t.Fatal("prune not durable")
	}
	if _, err = store.Admit(context.Background(), status(t, store).Revision, f.admission, f.participant); err != nil {
		t.Fatal("admit after retention", err)
	}
	if p := snapshot(t, store, "fresh-main").Participant; p == nil {
		t.Fatal("new participant not live")
	}
}

// A kept participant stays byte-identical, and a pruned ID that was recently
// revoked is still refused re-admission with the old classified refusal.
func TestRetainLeavesSurvivorsExactAndRecentRevocationsRefused(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 140))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	survivors := map[string]participantValue{}
	for id, p := range store.current.Participants {
		if id[:3] != "old" || !p.Revoked {
			survivors[id] = encodeParticipant(p.Value, p.Revoked)
		}
	}
	if _, err := store.Retain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.current.Participants) != len(survivors) {
		t.Fatal("wrong set kept")
	}
	for id, want := range survivors {
		p := store.current.Participants[id]
		if !reflect.DeepEqual(encodeParticipant(p.Value, p.Revoked), want) {
			t.Fatalf("%s changed", id)
		}
	}
	// recent-revoked ended 6 days ago: its ID is still a refused identity.
	f.admission.Policy.ExpiresAt = now.Add(time.Minute)
	f.participant.ParticipantID = "recent-revoked"
	_, err := store.Admit(context.Background(), status(t, store).Revision, f.admission, f.participant)
	failCode(t, err, "AUTHORITY_TASK_MISMATCH")
}

// AP-3, part one: a published connector chain still runs end to end on a pruned
// profile. PublishConnector reads Status afresh and expects revision+1 for the
// approval and for the admission, so the extra revision the prune consumed
// before the first publish of the lifetime breaks nothing.
func TestRetainThenPublishThenAdmitChainRuns(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 257))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	if _, err := store.Retain(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.store = store
	revision := status(t, store).Revision
	r, err := NewConnectorJournal(store)
	if err != nil {
		t.Fatal(err)
	}
	input := connectorInput(f)
	input.Admission.Policy.ExpiresAt = now.Add(time.Minute)
	input.Approval = f.approval
	published, err := r.PublishConnector(context.Background(), input)
	if err != nil || !published.OriginalPublished || published.Revision != revision+1 {
		t.Fatal("publish-then-admit after retention", published, err)
	}
	if snapshot(t, store, f.participant.ParticipantID).Participant == nil {
		t.Fatal("admitted participant not live")
	}
	if err = r.WithdrawConnector(context.Background(), f.participant.ParticipantID); err != nil {
		t.Fatal(err)
	}
	if status(t, store).Revision != revision+2 {
		t.Fatal("withdraw revision")
	}
}

// continuityDigest is the acknowledgement boot/computercontinuitywithdraw.go
// journals: it embeds the access Revision the Store held at that moment.
func continuityDigest(original string, planned transition.Receipt, s Status, fence uint64) string {
	data := fmt.Sprintf("farol.continuity-withdraw/1\x00%s\x00%s\x00%s\x00%d\x00%d\x00%d", original, planned.EffectID, planned.Digest, s.Revision, s.Generation, fence)
	h := sha256.Sum256([]byte(data))
	return hex.EncodeToString(h[:])
}

// AP-3, part two. A journaled continuity receipt does embed the access
// Revision, but nothing re-derives that digest after a restart: the journal
// owner accepts a receipt by format and by its effect pairing. A committed
// transition therefore restores byte-identically on a store whose Revision a
// prune advanced, the Store restarts again, and the history stays valid.
func TestRetainKeepsAJournaledContinuityReceiptValidAcrossRestart(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 140))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	ctx := context.Background()
	r := transitionIntent
	r.WorkspaceID, r.Root, r.ExpectedGeneration = "work", f.workspace, "3"
	if _, admitted, err := store.BeginTransition(ctx, r); err != nil || !admitted {
		t.Fatal("original intent", err)
	}
	for _, phase := range []transition.Phase{transition.Prepared, transition.WithdrawIntent} {
		if err := store.AdvanceTransition(ctx, r.OperationID, phase, transitionProof); err != nil {
			t.Fatal(phase, err)
		}
	}
	atWithdraw, err := store.TransitionEffectSnapshot(ctx, r.OperationID, transition.WithdrawIntent, transitionProof)
	if err != nil {
		t.Fatal(err)
	}
	ack := transition.Receipt{EffectID: transitionProof.EffectID, Digest: continuityDigest(r.OperationID, transitionProof, atWithdraw, 1)}
	if err = store.AdvanceTransition(ctx, r.OperationID, transition.WithdrawAcknowledged, ack); err != nil {
		t.Fatal(err)
	}

	// Mid-transition custody is untouched: Retain does nothing, even at 140.
	pending := readState(t, f)
	if dropped, err := store.Retain(ctx); err != nil || dropped.Dropped != 0 || dropped.Eligible == 0 || !bytes.Equal(readState(t, f), pending) {
		t.Fatal("retention touched unresolved continuity custody", dropped, err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openAt(t, f)
	if dropped, err := store.Retain(ctx); err != nil || dropped.Dropped != 0 || dropped.Eligible == 0 {
		t.Fatal("retention after a restart touched unresolved custody", dropped, err)
	}
	for _, phase := range []transition.Phase{transition.SettingsIntent, transition.SettingsAcknowledged, transition.PublishIntent, transition.PublishAcknowledged, transition.CloseIntent, transition.CloseAcknowledged} {
		if err = store.AdvanceTransition(ctx, r.OperationID, phase, transitionProof); err != nil {
			t.Fatal(phase, err)
		}
	}
	if err = store.CertifyTransition(ctx, r.OperationID, transition.Committed, transitionProof); err != nil {
		t.Fatal(err)
	}
	committed, err := store.TransitionStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}

	// The next start has no unresolved custody: it prunes, then restarts twice.
	store = openAt(t, f)
	revision := store.current.Revision
	dropped, err := store.Retain(ctx)
	if err != nil || dropped.Dropped == 0 || dropped.Dropped != dropped.Eligible || store.current.Revision != revision+1 {
		t.Fatal("prune on a committed-continuity profile", dropped, err)
	}
	for range 2 {
		if err = store.Close(); err != nil {
			t.Fatal(err)
		}
		store = openAt(t, f)
		got, err := store.TransitionStatus(ctx)
		if err != nil || !reflect.DeepEqual(got.Journal, committed.Journal) {
			t.Fatal("journaled continuity receipt changed or refused after the prune", err)
		}
	}
	entry := committed.Journal.Entries[0]
	if entry.WithdrawAck.Digest != ack.Digest || entry.WithdrawAck.Digest != continuityDigest(r.OperationID, transitionProof, atWithdraw, 1) {
		t.Fatal("receipt not the one journaled")
	}
	if store.current.Revision == atWithdraw.Revision {
		t.Fatal("the Revision it embeds is no longer current, as expected")
	}
}

// A pending original Stop fences current authority like an unresolved
// transition; retention leaves the snapshot exactly as it is.
func TestRetainSkipsWhileAnOriginalStopIsPending(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 140))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	f.store = store
	admittedStop(t, f, 1)
	before := readState(t, f)
	if dropped, err := store.Retain(context.Background()); err != nil || dropped.Dropped != 0 || dropped.Eligible == 0 || !bytes.Equal(readState(t, f), before) {
		t.Fatal("retention touched a pending Stop", dropped, err)
	}
}

// Fail-open: a cancelled start writes nothing, and an unknown publication
// poisons the Store, which Retain reports instead of hiding.
func TestRetainReportsAnUnusableStoreAndWritesNothingWhenCancelled(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 140))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	before := readState(t, f)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := store.Retain(cancelled); err == nil || !bytes.Equal(readState(t, f), before) {
		t.Fatal("cancelled retention wrote or hid its cause", err)
	}
	store.disk.syncDirectory = func(int) error { return unix.EIO }
	if _, err := store.Retain(context.Background()); err == nil {
		t.Fatal("unknown publication hidden", err)
	}
	if _, err := store.Status(context.Background()); err == nil {
		t.Fatal("a Store with an unknown publication kept serving")
	}
}

// The reviewer's byte-bound case: 200 recent participants with large policies
// (more than 1 MiB together) and 57 old revoked ones. The normal writer refuses
// any result of at most 256 participants above 1 MiB, so no writer-acceptable
// prune exists. Retain must not write a snapshot that would block a later
// publish or revoke: it skips, reports the undone work, and leaves the Store
// usable.
func TestRetainSkipsAndReportsWhenNoWriterAcceptablePruneExists(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	var specs []retentionSpec
	for i := range 200 {
		specs = append(specs, retentionSpec{id: fmt.Sprintf("recent-%03d", i), expires: now.Add(-6 * day), revoked: true, paths: 45})
	}
	for i := range 57 {
		specs = append(specs, retentionSpec{id: fmt.Sprintf("old-%03d", i), expires: now.Add(-9 * day), revoked: true})
	}
	retentionSnapshot(t, &f, now.Add(2*time.Hour), specs)
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	before := readState(t, f)
	if len(before) <= maxStateBytes || len(before) > maxReadStateBytes {
		t.Fatalf("fixture is not the reviewer's case: %d bytes", len(before))
	}
	previous, err := decodeState(testBinding, before)
	if err != nil {
		t.Fatal(err)
	}
	after := previous
	after.Participants = map[string]retainedParticipant{}
	for id, p := range previous.Participants {
		if id[:3] != "old" {
			after.Participants[id] = p
		}
	}
	if _, err = encodeNextState(testBinding, previous, after); err == nil {
		t.Fatal("the writer accepts this result; the fixture lost its point")
	}
	res, err := store.Retain(context.Background())
	if err != nil || res.Eligible != 57 || res.Dropped != 0 {
		t.Fatalf("want a reported skip, got %+v %v", res, err)
	}
	if !bytes.Equal(readState(t, f), before) || status(t, store).Revision != 9 {
		t.Fatal("a skipped prune changed the snapshot")
	}
	// The Store is healthy: an ordinary write still goes through.
	if err = store.RevokeParticipant(context.Background(), 9, "recent-000"); err != nil {
		t.Fatal("ordinary writer blocked after a skipped prune", err)
	}
}

// A known failure while staging the snapshot poisons the owner on the ordinary
// write path although nothing was published. Retain probes first, so a full disk
// at that point skips the pass and leaves the Store usable and startup going; the
// next pass, with room again, prunes.
func TestRetainStagingFailureLeavesTheStoreUsableAndRetriesLater(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 140))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	before := readState(t, f)
	sync := store.disk.syncSnapshot
	store.disk.syncSnapshot = func(int) error { return unix.ENOSPC }
	res, err := store.Retain(context.Background())
	if err != nil || res.Eligible == 0 || res.Dropped != 0 {
		t.Fatalf("a failed probe must skip without error: %+v %v", res, err)
	}
	if store.poisoned || !bytes.Equal(readState(t, f), before) {
		t.Fatal("a failed probe poisoned the Store or changed the snapshot")
	}
	if left, err := filepath.Glob(filepath.Join(f.root, ".computer-access-*")); err != nil || len(left) != 0 {
		t.Fatal("probe left a temporary file", left, err)
	}
	if _, err = store.Status(context.Background()); err != nil {
		t.Fatal("Store unusable after a skipped prune", err)
	}
	store.disk.syncSnapshot = sync
	res, err = store.Retain(context.Background())
	if err != nil || res.Dropped == 0 || res.Dropped != res.Eligible {
		t.Fatalf("the next pass did not prune: %+v %v", res, err)
	}
}

// A snapshot the 0.5.24 reader opens stays one it opens: the prune uses the
// writer's own bounds, not the wider read bound.
func TestRetainKeepsASnapshotWithinThePredecessorBoundsReadableByIt(t *testing.T) {
	f := fixtureState(t)
	now := f.clock.Now().Add(8 * day)
	retentionSnapshot(t, &f, now.Add(2*time.Hour), manyParticipants(now, 200))
	f.clock.ms.Store(now.UnixMilli())
	store := openAt(t, f)
	if predecessorAcceptsState(f.root, testBinding) != nil {
		t.Fatal("fixture should start within the 0.5.24 bounds")
	}
	if res, err := store.Retain(context.Background()); err != nil || res.Dropped == 0 {
		t.Fatal(res, err)
	}
	if err := predecessorAcceptsState(f.root, testBinding); err != nil {
		t.Fatal("prune left a snapshot the 0.5.24 reader refuses", err)
	}
}
