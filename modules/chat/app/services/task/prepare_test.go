package task

import (
	"errors"
	"sync"
	"testing"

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
