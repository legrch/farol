package prepared

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestAnAttachmentTaskIsStagedThenRecorded(t *testing.T) {
	s, e := started(t)
	got, err := prepare(ctx, s, attach(one))
	if err != nil || len(got.Files) != 1 || !got.Until.Equal(e.now.Add(task.Lifetime)) {
		t.Fatal(got, err)
	}
	did(t, e, "stage", "prepare")
}

func TestAReadOnlyTaskHasNoLedgerRecordAndNoCopy(t *testing.T) {
	s, e := started(t)
	if got, err := prepare(ctx, s, readonly(one)); err != nil || got.Files != nil {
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
			_, answers[i] = prepare(ctx, s, cmd)
		})
	}
	both.Wait()
	if (answers[0] == nil) == (answers[1] == nil) || !errors.Is(errors.Join(answers...), domain.ErrAttachmentPending) {
		t.Fatal(answers)
	}
	did(t, e, "stage", "prepare")
	next := readonly(other)
	next.Shown = s.held.ID()
	if _, err := prepare(ctx, s, next); err != domain.ErrReadPending {
		t.Fatal(err)
	}
}

// A cancel that never arrived holds nothing up: the next preparation gives up a
// held preview that was not sent and that the desktop no longer names.
func TestAPreviewTheDesktopNoLongerNamesIsGivenUp(t *testing.T) {
	for name, row := range map[string]struct {
		held  preview
		next  preview
		steps []string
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
	if _, err := prepare(ctx, s, next); err != domain.ErrAttachmentPending {
		t.Fatal(err)
	}
	if _, err := submit(s); err != nil {
		t.Fatal(err)
	}
	if _, err := prepare(ctx, s, attach(other)); err != domain.ErrAttachmentPending {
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
	if _, err := prepare(ctx, s, cmd); err != domain.ErrTaskReview {
		t.Fatal(err)
	}
	cmd = attach(one)
	cmd.Paths = nil
	if _, err := prepare(ctx, s, cmd); err != domain.ErrAttachmentSelection {
		t.Fatal(err)
	}
	cmd = attach("not-an-operation")
	if _, err := prepare(ctx, s, cmd); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
}

func TestACopyIsNotKeptWithoutItsRecord(t *testing.T) {
	for _, refusal := range []error{refusedStep, unknownStep} {
		s, e := started(t)
		e.fail["prepare"] = refusal
		if _, err := prepare(ctx, s, attach(one)); err != refusal {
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
		"a failed copy":   {"stage": domain.ErrAttachmentLeftover},
		"a failed record": {"prepare": refusedStep, "remove": domain.ErrAttachmentStaging},
	} {
		s, e := started(t)
		e.fail = steps
		if _, err := prepare(ctx, s, attach(one)); err == nil {
			t.Fatal(name)
		}
		e.fail, e.done = map[string]error{}, nil
		if _, err := prepare(ctx, s, attach(other)); err != domain.ErrAttachmentStaging {
			t.Fatal(name, err)
		}
		did(t, e)
		// A read-only task takes in no file.
		prepared(t, s, readonly(other))
	}
}

func TestALateCopyThatCouldNotBeTakenBackStopsFurtherFiles(t *testing.T) {
	s, held := stalled(t)
	held.fail["stage"] = domain.ErrAttachmentLeftover
	ended := begun(t, ctx, s, held)
	held.ring()
	if err := within(t, ended); err != domain.ErrAttachmentStaging {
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
	if got := refusal(t, s, operation.Attachment); got != domain.ErrAttachmentStaging.Code() {
		t.Fatal(got)
	}
}

func TestThePreviewAndPageCannotRewriteTheHeldQuestion(t *testing.T) {
	s, e := started(t)
	preview, err := prepare(ctx, s, attach(one))
	if err != nil {
		t.Fatal(err)
	}
	original := preview.Files[0]
	preview.Files[0] = task.File{
		Name:  "other",
		Bytes: 100,
	}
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

// slow holds the copy until it is released and lets a test ring the alarm that
// ends the wait for it.
type slow struct {
	*effects
	reading chan struct{}
	release chan struct{}
	removal chan struct{}
	ring    func()
}

func (s *slow) StageFiles(ctx context.Context, p repoport.StageFilesParams) ([]task.File, error) {
	s.reading <- struct{}{}
	<-s.release
	return s.effects.StageFiles(ctx, p)
}

func (s *slow) RemoveFiles(ctx context.Context, id string) error {
	err := s.effects.RemoveFiles(ctx, id)
	s.removal <- struct{}{}
	return err
}

func (s *slow) After(params clientport.AfterParams) clientport.Alarm {
	s.ring = params.Run
	return unarmed{}
}

func stalled(t *testing.T) (*Capability, *slow) {
	t.Helper()
	_, e := started(t)
	held := &slow{
		effects: e,
		reading: make(chan struct{}, 1),
		release: make(chan struct{}),
		removal: make(chan struct{}, 8),
	}
	s, err := New(Deps{
		Gate:   &sync.Mutex{},
		Ledger: held,
		Saved:  keeper{held.effects},
		Files:  held,
		Clock:  held,
		Log:    held,
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, held
}

// within fails a test whose answer waits for the copy.
func within[T any](t *testing.T, answer <-chan T) T {
	t.Helper()
	select {
	case got := <-answer:
		return got
	case <-time.After(5 * time.Second):
		t.Fatal("the answer waits for the copy")
		panic("unreachable")
	}
}

// begun starts a preparation and returns once its files are being read.
func begun(t *testing.T, caller context.Context, s *Capability, held *slow) <-chan error {
	t.Helper()
	ended := make(chan error, 1)
	go func() {
		_, err := prepare(caller, s, attach(one))
		ended <- err
	}()
	within(t, held.reading)
	return ended
}

func promptly(t *testing.T, command func() error) error {
	t.Helper()
	ended := make(chan error, 1)
	go func() { ended <- command() }()
	return within(t, ended)
}

func refusal(t *testing.T, s *Capability, kind operation.Kind) (got string) {
	t.Helper()
	err := promptly(t, func() error {
		currentResult, err := s.Current(ctx, capabilityport.CurrentParams{
			Kind:      kind,
			Workspace: "w",
			ID:        "",
			Shown:     "",
			Facts:     facts(),
		})
		if err == nil {
			got = currentResult.Refusal
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestASlowCopyHoldsNoOtherCommand(t *testing.T) {
	s, held := stalled(t)
	ended := begun(t, ctx, s, held)
	if got := refusal(t, s, operation.Attachment); got != domain.ErrAttachmentPending.Code() {
		t.Fatal(got)
	}
	if got := refusal(t, s, operation.Readonly); got != domain.ErrReadPending.Code() {
		t.Fatal(got)
	}
	for cmd, want := range map[*preview]error{
		{
			ID:    other,
			Kind:  operation.Attachment,
			Facts: facts(),
			Paths: []string{"/picked/b.txt"},
		}: domain.ErrAttachmentPending,
		{
			ID:        other,
			Kind:      operation.Readonly,
			Workspace: "w",
			Facts:     facts(),
		}: domain.ErrReadPending,
	} {
		if err := promptly(t, func() error { _, err := prepare(ctx, s, *cmd); return err }); err != want {
			t.Fatal(err, want)
		}
	}
	close(held.release)
	if err := within(t, ended); err != nil {
		t.Fatal(err)
	}
	did(t, held.effects, "stage", "prepare")
}

func TestACancelDuringTheCopyLeavesNothing(t *testing.T) {
	s, held := stalled(t)
	ended := begun(t, ctx, s, held)
	var cancelled *capabilityport.PreparedCancellation
	if err := promptly(t, func() (err error) {
		cancelled, err = s.Cancel(ctx, capabilityport.CancelParams{
			ID:         one,
			KeepRecord: false,
		})
		return err
	}); err != nil || !cancelled.Removed {
		t.Fatal(cancelled, err)
	}
	did(t, held.effects)
	close(held.release)
	if err := within(t, ended); err != domain.ErrAttachmentAbsent {
		t.Fatal(err)
	}
	did(t, held.effects, "stage", "remove")
}

func TestACopyThatTakesTooLongIsRefusedAndItsFilesRemoved(t *testing.T) {
	s, held := stalled(t)
	ended := begun(t, ctx, s, held)
	held.ring()
	if err := within(t, ended); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	// No further file is taken in while that read is out.
	if _, err := prepare(ctx, s, attach(other)); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if got := refusal(t, s, operation.Attachment); got != domain.ErrAttachmentStaging.Code() {
		t.Fatal(got)
	}
	if got := refusal(t, s, operation.Readonly); got != "" {
		t.Fatal(got)
	}
	did(t, held.effects)
	close(held.release)
	within(t, held.removal)
	if got := refusal(t, s, operation.Attachment); got != "" {
		t.Fatal(got)
	}
	did(t, held.effects, "stage", "remove")
}

func TestACallerThatLeavesDoesNotWaitForTheCopy(t *testing.T) {
	s, held := stalled(t)
	caller, leave := context.WithCancel(ctx)
	ended := begun(t, caller, s, held)
	leave()
	if err := within(t, ended); err != ErrUnavailable {
		t.Fatal(err)
	}
	close(held.release)
	within(t, held.removal)
	did(t, held.effects, "stage", "remove")
}
