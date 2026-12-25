package preservation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestObserveSelectsTheObservedDigests(t *testing.T) {
	h := &harness{}
	var seen []store.PreservedRecoveryInspection
	result, err := h.service().Observe(bounded(t), ObserveQuery{Input: observed(), Visit: func(v store.PreservedRecoveryInspection) error { seen = append(seen, v); return nil }})
	if err != nil || result == nil || len(seen) != 1 || seen[0].Plan.Selection != input().Selection {
		t.Fatalf("Observe = %v, %v, %+v", result, err, seen)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), recheck(), claimsClose))
}

func TestObserveRefusesSelectedDigestsBeforeAnyEffect(t *testing.T) {
	for n := range digests {
		h := &harness{}
		in := observed()
		[]*[32]byte{&in.Selection.HandoffDigest, &in.Selection.LifecycleDigest, &in.Selection.ResultsDigest}[n][0] = 1
		if result, err := h.service().Observe(bounded(t), ObserveQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { return nil }}); err != recovery.Refused || result != nil || len(h.events) != 0 {
			t.Fatalf("digest %d: %v, %v after %v", n, result, err, h.events)
		}
	}
	h := &harness{}
	if _, err := h.service().Observe(bounded(t), ObserveQuery{Input: observed()}); err != recovery.Refused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v", err)
	}
	// A selection whose digests the observation does not match is no plan.
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: observed(), Visit: func(store.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, recovery.Refused) {
		t.Fatal(err)
	}
}
