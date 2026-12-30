package task

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestTheStartRemovesEarlierCopies(t *testing.T) {
	s, e := started(t)
	if _, err := s.Recover(ctx, RecoverCommand{}); err != nil {
		t.Fatal(err)
	}
	did(t, e, "sweep")
	prepared(t, s, attach(one))
	e.done = nil
	// Never under a held task.
	if _, err := s.Recover(ctx, RecoverCommand{}); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
}

func TestACleanUpThatFailsEndsTheTakingInOfFiles(t *testing.T) {
	s, e := started(t)
	e.fail["sweep"] = errors.New("busy")
	if _, err := s.Recover(ctx, RecoverCommand{}); err != task.ErrStaging {
		t.Fatal(err)
	}
	if _, err := s.Prepare(ctx, attach(one)); err != task.ErrStaging {
		t.Fatal(err)
	}
}

func TestRestartDoesNotRestorePreviewApproval(t *testing.T) {
	earlier, e := held(t)
	restarted, err := New(earlier.parts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.Recover(ctx, RecoverCommand{}); err != nil {
		t.Fatal(err)
	}
	got, err := submit(restarted)
	if err != nil || got.Granted || got.Verdict.Code != task.ErrAttachmentAbsent.Code() || got.Files != nil {
		t.Fatal(got, err)
	}
	did(t, e, "sweep", "remove")
}
