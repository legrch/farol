package task

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// slow holds the copy until it is released and lets a test ring the alarm that
// ends the wait for it.
type slow struct {
	*effects
	reading, release, removal chan struct{}
	ring                      func()
}

func (s *slow) Stage(ctx context.Context, id string, paths []string) ([]task.File, error) {
	s.reading <- struct{}{}
	<-s.release
	return s.effects.Stage(ctx, id, paths)
}

func (s *slow) Remove(ctx context.Context, id string) error {
	err := s.effects.Remove(ctx, id)
	s.removal <- struct{}{}
	return err
}

func (s *slow) After(_ time.Duration, run func()) client.Alarm {
	s.ring = run
	return unarmed{}
}

func stalled(t *testing.T) (*Service, *slow) {
	t.Helper()
	_, e := started(t)
	held := &slow{effects: e, reading: make(chan struct{}, 1), release: make(chan struct{}), removal: make(chan struct{}, 8)}
	s, err := New(Dependencies{Gate: &sync.Mutex{}, Ledger: held, Saved: keeper{held.effects}, Files: held, Clock: held, Log: held})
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
func begun(t *testing.T, caller context.Context, s *Service, held *slow) <-chan error {
	t.Helper()
	ended := make(chan error, 1)
	go func() {
		_, err := s.Prepare(caller, attach(one))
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

func refusal(t *testing.T, s *Service, kind operation.Kind) (got string) {
	t.Helper()
	err := promptly(t, func() error {
		answer, err := s.Current(ctx, CurrentQuery{Kind: kind, Workspace: "w", Facts: facts()})
		if err == nil {
			got = answer.Refusal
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
	if got := refusal(t, s, operation.Attachment); got != task.ErrAttachmentPending.Code() {
		t.Fatal(got)
	}
	if got := refusal(t, s, operation.Readonly); got != task.ErrReadPending.Code() {
		t.Fatal(got)
	}
	for cmd, want := range map[*PrepareCommand]error{
		{ID: other, Kind: operation.Attachment, Facts: facts(), Paths: []string{"/picked/b.txt"}}: task.ErrAttachmentPending,
		{ID: other, Kind: operation.Readonly, Workspace: "w", Facts: facts()}:                     task.ErrReadPending,
	} {
		if err := promptly(t, func() error { _, err := s.Prepare(ctx, *cmd); return err }); err != want {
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
	var cancelled *CancelResult
	if err := promptly(t, func() (err error) {
		cancelled, err = s.Cancel(ctx, CancelCommand{ID: one})
		return err
	}); err != nil || !cancelled.Removed {
		t.Fatal(cancelled, err)
	}
	did(t, held.effects)
	close(held.release)
	if err := within(t, ended); err != task.ErrAttachmentAbsent {
		t.Fatal(err)
	}
	did(t, held.effects, "stage", "remove")
}

func TestACopyThatTakesTooLongIsRefusedAndItsFilesRemoved(t *testing.T) {
	s, held := stalled(t)
	ended := begun(t, ctx, s, held)
	held.ring()
	if err := within(t, ended); err != task.ErrStaging {
		t.Fatal(err)
	}
	// No further file is taken in while that read is out.
	if _, err := s.Prepare(ctx, attach(other)); err != task.ErrStaging {
		t.Fatal(err)
	}
	if got := refusal(t, s, operation.Attachment); got != task.ErrStaging.Code() {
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
