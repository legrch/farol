package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// restorer stands for the continuity over the store.
type restorer struct {
	restored []RestoreCommand
	deleted  []DeleteCommand
	answer   RestoreResult
	err      error
	// during runs inside a restore.
	during func()
}

func (r *restorer) Restore(_ context.Context, cmd RestoreCommand) (*RestoreResult, error) {
	r.restored = append(r.restored, cmd)
	if r.during != nil {
		r.during()
	}
	if r.err != nil {
		return nil, r.err
	}
	answer := r.answer
	return &answer, nil
}

func (r *restorer) Delete(_ context.Context, cmd DeleteCommand) (*DeleteResult, error) {
	r.deleted = append(r.deleted, cmd)
	return &DeleteResult{}, r.err
}

func fenceOf(r *Recovery) *RecoverResult { return r.Concluded(ConcludedQuery{}).Fence }

func TestAStoreWithoutAFenceRecordIsNotRead(t *testing.T) {
	store, records := &restorer{}, &fences{}
	r := NewRecovery(HoldFences(records), store)
	if fenceOf(r) != nil {
		t.Fatal("concluded before it ran")
	}
	for range 2 {
		got, err := r.Run(context.Background(), RunCommand{Tasks: []string{"task"}, Loaded: true})
		if err != nil || got.Restored || got.Code != "" {
			t.Fatal(got, err)
		}
	}
	if len(store.restored) != 0 || records.listed != 1 || fenceOf(r).Status != FenceUntouched {
		t.Fatal(store.restored, records.listed, fenceOf(r))
	}
}

func TestARecoveryRestoresOnceAndKeepsWhatItConcluded(t *testing.T) {
	// Records that cannot be listed count as standing.
	for name, records := range map[string]*fences{"standing": {standing: true}, "unlisted": {unlisted: failed}} {
		store := &restorer{answer: RestoreResult{Views: []TaskView{{TaskID: "task"}},
			Fence: RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: true}}}
		r := NewRecovery(HoldFences(records), store)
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
	r := NewRecovery(HoldFences(&fences{standing: true}), store)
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
	store := &restorer{during: cut, answer: RestoreResult{Fence: RecoverResult{Status: FenceReconciled}}}
	r := NewRecovery(HoldFences(&fences{standing: true}), store)
	for range 2 {
		if got, err := r.Run(ctx, RunCommand{}); got != nil || !errors.Is(err, context.Canceled) {
			t.Fatal(got, err)
		}
	}
	if len(store.restored) != 1 || fenceOf(r) != nil {
		t.Fatal(store.restored, fenceOf(r))
	}
}

// The last record is what sends the next launch into the store, so none comes
// down before the missing ones were raised, or something else stands.
func TestNoFenceComesDownBeforeTheRecoveryConcluded(t *testing.T) {
	for name, c := range map[string]struct {
		run    bool
		none   bool
		err    error
		fence  RecoverResult
		follow bool
	}{
		"not run":                     {},
		"nothing stood":               {run: true, none: true, follow: true},
		"reconciled":                  {run: true, fence: RecoverResult{Status: FenceReconciled}, follow: true},
		"the store was not read":      {run: true, fence: RecoverResult{Status: FenceKept, Code: storeUnreadable}},
		"a task was not read":         {run: true, fence: RecoverResult{Status: FenceKept, Code: taskUnreadable}},
		"held by the sentinel":        {run: true, fence: RecoverResult{Status: FenceKept, Code: fenceUnreconciled, Held: true}, follow: true},
		"not even the sentinel holds": {run: true, fence: RecoverResult{Status: FenceKept, Code: fenceUnreconciled}},
		"failed":                      {run: true, err: failed},
	} {
		t.Run(name, func(t *testing.T) {
			records := &fences{standing: !c.none}
			held, during := HoldFences(records), 0
			down := func() {
				if held.Lower(context.Background(), "operation") != nil || held.Release(context.Background(), "task") != nil {
					t.Fatal("refused")
				}
			}
			store := &restorer{err: c.err, answer: RestoreResult{Fence: c.fence}}
			store.during = func() { down(); during = len(records.lowered) + len(records.released) }
			r := NewRecovery(held, store)
			down()
			if len(records.lowered)+len(records.released) != 0 {
				t.Fatal("before it ran")
			}
			if c.run {
				if _, err := r.Run(context.Background(), RunCommand{}); err != nil {
					t.Fatal(err)
				}
			}
			down()
			if during != 0 || (len(records.lowered) == 1) != c.follow || (len(records.released) == 1) != c.follow {
				t.Fatal(during, records.lowered, records.released)
			}
		})
	}
}

func TestForgetRemovesUnderTheStoredModel(t *testing.T) {
	store := &restorer{}
	r := NewRecovery(HoldFences(&fences{}), store)
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); err != nil {
		t.Fatal(err)
	}
	store.err = failed
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); !errors.Is(err, failed) {
		t.Fatal(err)
	}
	want := DeleteCommand{TaskID: "task", ModelID: "chatgpt"}
	if !reflect.DeepEqual(store.deleted, []DeleteCommand{want, want}) {
		t.Fatal(store.deleted)
	}
}

// A removal beside a recovery that has read the context would leave the fence
// which the recovery then raises for it.
func TestARemovalWaitsForTheRecoveryUnderWay(t *testing.T) {
	reading, finish := make(chan struct{}), make(chan struct{})
	store := &restorer{during: func() { close(reading); <-finish }}
	r := NewRecovery(HoldFences(&fences{standing: true}), store)
	ran := make(chan error, 1)
	go func() {
		_, err := r.Run(context.Background(), RunCommand{})
		ran <- err
	}()
	<-reading
	ended, end := context.WithCancel(context.Background())
	end()
	if _, err := r.Forget(ended, ForgetCommand{TaskID: "task"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(finish)
	if err := <-ran; err != nil || len(store.deleted) != 0 {
		t.Fatal(err, store.deleted)
	}
	if _, err := r.Forget(context.Background(), ForgetCommand{TaskID: "task"}); err != nil || len(store.deleted) != 1 {
		t.Fatal(err, store.deleted)
	}
}

func TestALaunchWithoutAStoreRecoversAndConcludesNothing(t *testing.T) {
	var absent *Recovery
	_, run := absent.Run(context.Background(), RunCommand{})
	_, forget := absent.Forget(context.Background(), ForgetCommand{TaskID: "task"})
	for _, err := range []error{run, forget} {
		if failure.Of(err) != failure.Unavailable {
			t.Fatal(err)
		}
	}
	if fenceOf(absent) != nil {
		t.Fatal("concluded")
	}
}
