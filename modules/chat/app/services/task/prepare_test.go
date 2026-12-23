package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/modules/chat/domain/task"
)

func TestAnAttachmentTaskIsStagedThenRecorded(t *testing.T) {
	s, e := started(t)
	got, err := s.Prepare(ctx, attach(one))
	if err != nil || len(got.Files) != 1 || !got.Until.Equal(e.now.Add(task.Lifetime)) {
		t.Fatal(got, err)
	}
	did(t, e, "stage", "prepare")
}

func TestAReadOnlyTaskHasNoLedgerRecordAndNoCopy(t *testing.T) {
	s, e := started(t)
	if got, err := s.Prepare(ctx, readonly(one)); err != nil || got.Files != nil {
		t.Fatal(got, err)
	}
	did(t, e)
}

func TestOfTwoPreparationsOneIsHeld(t *testing.T) {
	s, e := started(t)
	answers := make([]error, 2)
	var both sync.WaitGroup
	for i, id := range []string{one, other} {
		both.Go(func() { _, answers[i] = s.Prepare(ctx, attach(id)) })
	}
	both.Wait()
	if (answers[0] == nil) == (answers[1] == nil) || !errors.Is(errors.Join(answers...), task.ErrAttachmentPending) {
		t.Fatal(answers)
	}
	did(t, e, "stage", "prepare")
	if _, err := s.Prepare(ctx, readonly(other)); err != task.ErrReadPending {
		t.Fatal(err)
	}
}

func TestAnExpiredTaskIsGivenUpByTheNextPreparation(t *testing.T) {
	s, e := started(t)
	prepared(t, s, attach(one))
	e.now, e.done = e.now.Add(task.Lifetime), nil
	prepared(t, s, attach(other))
	did(t, e, "remove", "discard", "stage", "prepare")
}

func TestNothingIsCopiedForARefusedPreparation(t *testing.T) {
	s, e := started(t)
	cmd := attach(one)
	cmd.Facts.Settings.ReviewRequired = true
	if _, err := s.Prepare(ctx, cmd); err != task.ErrReview {
		t.Fatal(err)
	}
	cmd = attach(one)
	cmd.Paths = nil
	if _, err := s.Prepare(ctx, cmd); err != task.ErrSelection {
		t.Fatal(err)
	}
	cmd = attach("not-an-operation")
	if _, err := s.Prepare(ctx, cmd); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
}

func TestACopyIsNotKeptWithoutItsRecord(t *testing.T) {
	for _, refusal := range []error{refusedStep, unknownStep} {
		s, e := started(t)
		e.fail["prepare"] = refusal
		if _, err := s.Prepare(ctx, attach(one)); err != refusal {
			t.Fatal(err)
		}
		did(t, e, "stage", "prepare", "remove")
		e.fail["prepare"] = nil
		prepared(t, s, attach(other))
	}
}

// A copy that stayed, by whichever way it was to go, ends the taking in of
// files.
func TestACopyThatCouldNotBeTakenBackStopsFurtherFiles(t *testing.T) {
	for name, steps := range map[string]map[string]error{
		"a failed copy":   {"stage": task.ErrLeftover},
		"a failed record": {"prepare": refusedStep, "remove": task.ErrStaging},
	} {
		s, e := started(t)
		e.fail = steps
		if _, err := s.Prepare(ctx, attach(one)); err == nil {
			t.Fatal(name)
		}
		e.fail, e.done = map[string]error{}, nil
		if _, err := s.Prepare(ctx, attach(other)); err != task.ErrStaging {
			t.Fatal(name, err)
		}
		did(t, e)
		// A read-only task takes in no file.
		prepared(t, s, readonly(other))
	}
}

func TestALateCopyThatCouldNotBeTakenBackStopsFurtherFiles(t *testing.T) {
	s, held := stalled(t)
	held.fail["stage"] = task.ErrLeftover
	ended := begun(t, ctx, s, held)
	held.ring()
	if err := within(t, ended); err != task.ErrStaging {
		t.Fatal(err)
	}
	close(held.release)
	// Nothing tells that the read has returned but what follows from it.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		err := promptly(t, func() error {
			s.parts.Gate.Lock()
			defer s.parts.Gate.Unlock()
			if s.pending != nil {
				return ErrUnavailable
			}
			return nil
		})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the read was not taken back")
		}
	}
	if got := refusal(t, s, operation.Attachment); got != task.ErrStaging.Code() {
		t.Fatal(got)
	}
}
