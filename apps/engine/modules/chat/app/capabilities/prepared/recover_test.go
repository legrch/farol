package prepared

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestTheStartRemovesEarlierCopies(t *testing.T) {
	s, e := started(t)
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	did(t, e, "sweep")
	prepared(t, s, attach(one))
	e.done = nil
	// Never under a held task.
	if err := s.Recover(ctx); err != ErrUnavailable {
		t.Fatal(err)
	}
	did(t, e)
}

func TestACleanUpThatFailsEndsTheTakingInOfFiles(t *testing.T) {
	s, e := started(t)
	e.fail["sweep"] = errors.New("busy")
	if err := s.Recover(ctx); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
	if _, err := prepare(ctx, s, attach(one)); err != domain.ErrAttachmentStaging {
		t.Fatal(err)
	}
}

func TestRestartDoesNotRestorePreviewApproval(t *testing.T) {
	earlier, e := held(t)
	restarted, err := New(earlier.parts)
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := submit(restarted)
	if err != nil || got.Granted || got.Verdict.Code != domain.ErrAttachmentAbsent.Code() || got.Files != nil {
		t.Fatal(got, err)
	}
	did(t, e, "sweep", "remove")
}
