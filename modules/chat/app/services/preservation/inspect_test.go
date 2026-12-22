package preservation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/capabilities/archive"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/domain/recovery"
)

func TestInspectHoldsEveryClaimAcrossTwoRechecksThroughThePeer(t *testing.T) {
	h := &harness{}
	var seen []store.PreservedRecoveryInspection
	result, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(v store.PreservedRecoveryInspection) error {
		h.record("visit")
		seen = append(seen, v)
		return nil
	}})
	if err != nil || result == nil || len(seen) != 1 {
		t.Fatalf("Inspect = %v, %v after %d visits", result, err, len(seen))
	}
	requireEvents(t, h, join(claimsOpen, recheck(), sequence("visit"), recheck(), claimsClose))
	v := seen[0]
	if v.Computer != computerRoot || v.Chat != chatRoot || v.Task != taskRoot || v.Handoff.Steps != 2 || v.Plan.Selection != input().Selection || v.Plan.ArchiveName != "chat-retired-x" || v.EmptyMutations == nil || v.Mutations != nil || v.Access.Digest != input().AccessDigest || v.Lifecycle.SnapshotDigest != digests[1] || v.Results.SnapshotDigest != digests[2] {
		t.Fatalf("observation = %+v", v)
	}
}

func TestInspectSelectsTheOwnerInspectionForMutations(t *testing.T) {
	h := &harness{}
	in := input()
	in.Mutations = []recovery.ComputerOwnerRecord{{Key: "k"}}
	var seen *recovery.ComputerOwnerInspection
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(v store.PreservedRecoveryInspection) error { seen = v.Mutations; return nil }}); err != nil || seen == nil {
		t.Fatal(err)
	}
	open := append(append([]string(nil), claimsOpen[:len(claimsOpen)-1]...), "owner")
	closing := append([]string{"owner close"}, claimsClose[1:]...)
	requireEvents(t, h, join(open, recheck(), recheck(), closing))
}

func TestInspectReturnsTheVisitorErrorAfterItsFinalRecheck(t *testing.T) {
	h := &harness{}
	failure := errors.New("visitor")
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(store.PreservedRecoveryInspection) error { return failure }}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	requireEvents(t, h, join(claimsOpen, recheck(), recheck(), claimsClose))
}

func TestInspectRefusesBeforeAnyEffect(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx  context.Context
		edit func(*store.PreservedRecoveryInput, *harness)
	}{
		"unbounded": {context.Background(), func(*store.PreservedRecoveryInput, *harness) {}},
		"cancelled": {cancelled, func(*store.PreservedRecoveryInput, *harness) {}},
		"invalid profile": {nil, func(_ *store.PreservedRecoveryInput, h *harness) {
			h.fail = map[string]error{"invalid profile": archive.Refused}
		}},
		"owner identifier":    {nil, func(in *store.PreservedRecoveryInput, _ *harness) { in.OwnerID = "" }},
		"computer identifier": {nil, func(in *store.PreservedRecoveryInput, _ *harness) { in.ComputerID = "" }},
		"other build":         {nil, func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.BuildID = "other" }},
		"other profile":       {nil, func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.Current.Scope.ProfileID = "p2" }},
		"no generation":       {nil, func(in *store.PreservedRecoveryInput, _ *harness) { in.Selection.Current.Scope.BackendGeneration = "" }},
		"129 owner mutations": {nil, func(in *store.PreservedRecoveryInput, _ *harness) {
			in.Mutations = make([]recovery.ComputerOwnerRecord, 129)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			h := &harness{}
			in := input()
			c.edit(&in, h)
			ctx := c.ctx
			if ctx == nil {
				ctx = bounded(t)
			}
			if result, err := h.service().Inspect(ctx, InspectQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { t.Fatal("visited"); return nil }}); err != archive.Refused || result != nil {
				t.Fatalf("Inspect = %v, %v", result, err)
			}
			requireEvents(t, h, nil)
		})
	}
	h := &harness{}
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input()}); err != archive.Refused || len(h.events) != 0 {
		t.Fatalf("nil visitor = %v after %v", err, h.events)
	}
	in := input()
	in.Mutations = make([]recovery.ComputerOwnerRecord, 128)
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { return nil }}); err == archive.Refused || len(h.events) == 0 {
		t.Fatalf("128 owner mutations = %v after %v", err, h.events)
	}
}

func TestInspectRefusesAnotherChatOrParentAfterQualification(t *testing.T) {
	for name, edit := range map[string]func(*store.PreservedRecoveryInput){
		"chat":   func(in *store.PreservedRecoveryInput) { in.Selection.Current.ChatRoot.Inode = 9 },
		"parent": func(in *store.PreservedRecoveryInput) { in.Selection.Current.ParentRoot.Inode = 9 },
	} {
		h := &harness{}
		in := input()
		edit(&in)
		if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: in, Visit: func(store.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, archive.Refused) || err.Error() != string(archive.Refused) {
			t.Fatal(name, err)
		}
		requireEvents(t, h, sequence("qualify", "profile close"))
	}
}

func TestInspectRefusesAMissingLifecycleOrAnotherScope(t *testing.T) {
	h := &harness{fail: map[string]error{"no lifecycle": errors.New("set")}}
	if _, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(store.PreservedRecoveryInspection) error { return nil }}); !errors.Is(err, archive.Refused) {
		t.Fatal(err)
	}
	requireEvents(t, h, sequence("qualify", "task", "access", "handoff", "lifecycle", "results", "results close", "lifecycle close", "handoff close", "access close", "task close", "profile close"))
}

func TestInspectJoinsEveryCloseErrorInReverseOrder(t *testing.T) {
	lifecycle, access, profileClose := errors.New("lifecycle close"), errors.New("access close"), errors.New("profile close")
	h := &harness{fail: map[string]error{"lifecycle close": lifecycle, "access close": access, "profile close": profileClose}}
	_, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(store.PreservedRecoveryInspection) error { return nil }})
	if got := err.Error(); got != "lifecycle close\naccess close\nprofile close" || !errors.Is(err, lifecycle) || !errors.Is(err, access) || !errors.Is(err, profileClose) {
		t.Fatalf("error = %q", got)
	}
}

func TestInspectStopsAtTheFirstFailedRecheck(t *testing.T) {
	// The original claims and inventory are rechecked together; the first
	// failed recheck stops before the namespaces.
	for step, last := range map[string]string{"inventory verify": "inventory verify", "namespaces": "namespaces", "handoff verify": "inventory verify"} {
		failure := errors.New(step)
		h := &harness{fail: map[string]error{step: failure}}
		_, err := h.service().Inspect(bounded(t), InspectQuery{Input: input(), Visit: func(store.PreservedRecoveryInspection) error { t.Fatal("visited"); return nil }})
		if !errors.Is(err, failure) {
			t.Fatal(step, err)
		}
		at := 0
		for at < len(claimsOpen) && claimsOpen[at] != last {
			at++
		}
		requireEvents(t, h, join(claimsOpen[:at+1], sequence("results close", "lifecycle close", "handoff close", "access close", "task close", "profile close")))
	}
}
