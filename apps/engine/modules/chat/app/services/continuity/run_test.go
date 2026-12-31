package continuity

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func TestARecoveryRestoresOnceAndKeepsWhatItConcluded(t *testing.T) {
	// Records that cannot be listed count as standing.
	for name, records := range map[string]*fences{"standing": {standing: true}, "unlisted": {unlisted: failed}} {
		store := &restorer{answer: RestoreResult{Views: []TaskView{{TaskID: "task"}},
			Fence: session.Fence{Status: session.FenceKept, Code: fenceUnreconciled, Held: true}}}
		r := New(HoldFences(records), store)
		first, err := r.Run(context.Background(), RunCommand{Tasks: []string{"task"}, Loaded: true})
		if err != nil || !first.Restored || !reflect.DeepEqual(first.Views, store.answer.Views) {
			t.Fatal(name, first, err)
		}
		second, err := r.Run(context.Background(), RunCommand{})
		if err != nil || second.Restored || second.Code != "" {
			t.Fatal(name, second, err)
		}
		// The values an earlier version bound the contexts to.
		want := []RestoreCommand{{Tasks: []string{"task"}, Loaded: true, ModelID: "chatgpt"}}
		if !reflect.DeepEqual(store.restored, want) || *fenceOf(r) != store.answer.Fence {
			t.Fatal(name, store.restored, fenceOf(r))
		}
	}
}

func TestAFailedRecoveryConcludesNothingAndIsNotRunAgain(t *testing.T) {
	store := &restorer{err: errors.New("disk")}
	r := New(HoldFences(&fences{standing: true}), store)
	got, err := r.Run(context.Background(), RunCommand{})
	if err != nil || got.Restored || got.Code != "CONTEXT_STATE_UNREADABLE" || fenceOf(r) != nil {
		t.Fatal(got, err, fenceOf(r))
	}
	if got, err = r.Run(context.Background(), RunCommand{}); err != nil || got.Code != "" || len(store.restored) != 1 {
		t.Fatal(got, err, store.restored)
	}
}

func TestACutOffRecoveryConcludesNothing(t *testing.T) {
	ctx, cut := context.WithCancel(context.Background())
	store := &restorer{during: cut, answer: RestoreResult{Fence: session.Fence{Status: session.FenceReconciled}}}
	r := New(HoldFences(&fences{standing: true}), store)
	for range 2 {
		if got, err := r.Run(ctx, RunCommand{}); got != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(got, err)
		}
	}
	if len(store.restored) != 1 || fenceOf(r) != nil {
		t.Fatal(store.restored, fenceOf(r))
	}
}

func TestARecoveryCutOffWhileTheRecordsAreListedConcludesNothing(t *testing.T) {
	ctx, cut := context.WithCancel(context.Background())
	records := &fences{during: cut}
	store := &restorer{answer: RestoreResult{Fence: session.Fence{Status: session.FenceReconciled}}}
	held := HoldFences(records)
	r := New(held, store)
	if got, err := r.Run(ctx, RunCommand{}); got != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
	select {
	case <-r.concluded:
		t.Fatal("concluded")
	default:
	}
	if err := held.Lower(context.Background(), "operation"); err != nil || len(records.lowered) != 0 {
		t.Fatal(err, records.lowered)
	}
	records.during, records.standing = nil, true
	got, err := r.Run(context.Background(), RunCommand{})
	if err != nil || !got.Restored || len(store.restored) != 1 || *fenceOf(r) != store.answer.Fence {
		t.Fatal(got, err, store.restored, fenceOf(r))
	}
}
