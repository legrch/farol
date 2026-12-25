package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func cancel(t *testing.T, s *Service, id string, keep bool) bool {
	t.Helper()
	got, err := s.Cancel(ctx, CancelCommand{ID: id, KeepRecord: keep})
	if err != nil {
		t.Fatal(err)
	}
	return got.Removed
}

func TestWhatACancelKeeps(t *testing.T) {
	for _, row := range []struct {
		name string
		keep bool
		sent bool
		want []string
	}{
		{"a preview", false, false, []string{"remove", "discard"}},
		{"a preview at Quit", true, false, []string{"remove"}},
		{"a sent task", false, true, []string{"remove"}},
	} {
		s, e := held(t)
		if row.sent {
			if _, err := submit(s); err != nil {
				t.Fatal(err)
			}
			e.done = nil
		}
		if !cancel(t, s, one, row.keep) {
			t.Fatal(row.name)
		}
		did(t, e, row.want...)
		prepared(t, s, attach(other))
	}
}

func TestAReadOnlyTaskOnlyForgets(t *testing.T) {
	s, e := started(t)
	prepared(t, s, readonly(one))
	cancel(t, s, one, false)
	did(t, e)
	prepared(t, s, readonly(other))
}

// The copies of a task that is no longer held are still removed.
func TestAnUnheldOperationLosesItsCopiesOnly(t *testing.T) {
	s, e := held(t)
	cancel(t, s, other, false)
	did(t, e, "remove")
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal("the held one was lost", got, err)
	}
	if _, err := s.Cancel(ctx, CancelCommand{ID: ".."}); err != ErrUnavailable {
		t.Fatal(err)
	}
}

func TestACopyThatStaysEndsTheTakingInOfFiles(t *testing.T) {
	s, e := held(t)
	e.fail["remove"] = errors.New("busy")
	if cancel(t, s, one, false) {
		t.Fatal("reported removed")
	}
	did(t, e, "remove", "discard")
	if _, err := s.Prepare(ctx, attach(other)); err != task.ErrStaging {
		t.Fatal(err)
	}
	did(t, e)
	prepared(t, s, readonly(other))
}

// The copies are gone whatever the ledger answers: that is said beside the
// record that was not discarded.
func TestARecordThatWasNotDiscardedIsSaidBesideTheRemoval(t *testing.T) {
	s, e := held(t)
	e.fail["discard"] = unknownStep
	got, err := s.Cancel(ctx, CancelCommand{ID: one})
	if err != nil || !got.Removed || got.Discard != unknownStep {
		t.Fatal(got, err)
	}
	did(t, e, "remove", "discard")
}
