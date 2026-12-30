package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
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
		both.Go(func() {
			// Whichever is held first is what the desktop shows.
			cmd := attach(id)
			cmd.Shown = []string{other, one}[i]
			_, answers[i] = s.Prepare(ctx, cmd)
		})
	}
	both.Wait()
	if (answers[0] == nil) == (answers[1] == nil) || !errors.Is(errors.Join(answers...), task.ErrAttachmentPending) {
		t.Fatal(answers)
	}
	did(t, e, "stage", "prepare")
	next := readonly(other)
	next.Shown = s.held.ID()
	if _, err := s.Prepare(ctx, next); err != task.ErrReadPending {
		t.Fatal(err)
	}
}

// A cancel that never arrived holds nothing up: the next preparation gives up a
// held preview that was not sent and that the desktop no longer names.
func TestAPreviewTheDesktopNoLongerNamesIsGivenUp(t *testing.T) {
	for name, row := range map[string]struct {
		held, next PrepareCommand
		steps      []string
	}{
		"read-only for read-only":   {readonly(one), readonly(other), nil},
		"read-only for attachment":  {readonly(one), attach(other), []string{"stage", "prepare"}},
		"attachment for read-only":  {attach(one), readonly(other), []string{"remove", "discard"}},
		"attachment for attachment": {attach(one), attach(other), []string{"remove", "discard", "stage", "prepare"}},
	} {
		s, e := started(t)
		prepared(t, s, row.held)
		e.done = nil
		if got := ask(t, s, row.next.Kind, "", facts()); got.Refusal != "" {
			t.Fatal(name, got.Refusal)
		}
		did(t, e)
		prepared(t, s, row.next)
		did(t, e, row.steps...)
	}
}

// One that the desktop still shows, or whose Send was granted, keeps its place.
func TestAShownOrSentPreviewIsNotReplaced(t *testing.T) {
	s, _ := held(t)
	next := attach(other)
	next.Shown = one
	if _, err := s.Prepare(ctx, next); err != task.ErrAttachmentPending {
		t.Fatal(err)
	}
	if _, err := submit(s); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Prepare(ctx, attach(other)); err != task.ErrAttachmentPending {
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

func TestThePreviewAndPageCannotRewriteTheHeldQuestion(t *testing.T) {
	s, e := started(t)
	preview, err := s.Prepare(ctx, attach(one))
	if err != nil {
		t.Fatal(err)
	}
	original := preview.Files[0]
	preview.Files[0] = task.File{Name: "other", Bytes: 100}
	page, err := submit(s)
	if err != nil || !page.Granted || page.Files[0] != original || page.Message != task.Compose([]task.File{original}) {
		t.Fatal(page, err)
	}
	page.Files[0].Bytes = 200
	late := ended()
	late.ID = other
	if got, err := s.Finish(ctx, late); err != ErrUnavailable || got != nil {
		t.Fatal("late answer took the current task", got, err)
	}
	if got, err := s.Finish(ctx, ended()); err != nil || got.RecordErr != nil || e.ended.Bytes != original.Bytes {
		t.Fatal(got, err, e.ended)
	}
	did(t, e, "stage", "prepare", "verify", "intent", "remove", "keep "+one, "retain")
}
