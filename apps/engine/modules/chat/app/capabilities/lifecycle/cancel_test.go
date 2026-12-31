package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestPendingWriteWithdrawsBeforeIOAndLateCommitCannotUndoCancel(t *testing.T) {
	t.Run("late cancellation during the next admission", lateCancellationLeavesTheNextWriterAlone)

	s, j, _, _ := owner(t)
	h := admit(t, s, "1")
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(w repo.JournalWrite) {
		if w.Entry.Kind == "enqueue" {
			close(entered)
			<-release
		}
	}
	done := make(chan error, 1)
	go func() { _, err := applyOn(s, context.Background(), h, enqueue()); done <- err }()
	<-entered
	expectUnavailable(t, h)
	if view, err := s.queue.Snapshot(h.fixed.Identity()); err != nil || view.Phase != turn.Admitted {
		t.Fatal("uncommitted candidate published", view, err)
	}
	if _, err := applyOn(s, context.Background(), h, enqueue()); !errors.Is(err, domainlifecycle.Busy) {
		t.Fatal("parallel journal writer", err)
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("pending cancel became settled absence", err)
	}
	close(release)
	if err := <-done; !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("late commit won", err)
	}
	expectUnavailable(t, h)
	if j.count() != 2 || s.revision != 1 {
		t.Fatal("late commit changed live revision")
	}
	if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, domainlifecycle.Unsettled) {
		t.Fatal("rebound after revoke", err)
	}
}

func TestCancelBeforeAndAfterSendPreservesConservativeLifecycle(t *testing.T) {
	for _, sent := range []bool{false, true} {
		t.Run(fmt.Sprint(sent), func(t *testing.T) {
			s, _, _, _ := owner(t)
			h := admit(t, s, "1")
			binding := prepared(t, s, h)
			if sent {
				if _, err := sendOn(s, context.Background(), h, "prompt", 1000, "failure"); err != nil {
					t.Fatal(err)
				}
			}
			view, err := cancelOn(s, context.Background(), h, "cancel")
			if err != nil {
				t.Fatal(err)
			}
			if sent {
				if view.Phase != turn.Unknown {
					t.Fatal(view)
				}
				expectUnavailable(t, h)
			} else {
				if view.Phase != turn.Cancelled || view.LifecycleSettled {
					t.Fatal(view)
				}
				expectCurrent(t, h, false)
				applyOK(t, s, h, acknowledge("cancel"))
				applyOK(t, s, h, settle(turn.QuiescenceEvidence{Binding: binding, ResultID: "cancel", Sequence: 1, Confirmed: true}))
				applyOK(t, s, h, release(binding.Reservation))
			}
		})
	}
}

func cancelOn(s *Capability, ctx context.Context, h *handle, resultID string) (*turn.Snapshot, error) {
	m, err := s.stage(ctx, h, true, func(q *turn.Queue, before turn.Snapshot) (repo.JournalEntry, error) {
		after, err := q.Cancel(h.fixed.Identity(), resultID)
		return repo.JournalEntry{Binding: h.fixed, Kind: "cancel", Before: before, After: after, Closed: true}, err
	})
	if err != nil {
		return nil, err
	}
	if err := s.commit(ctx, m, true); err != nil {
		return nil, err
	}
	return &m.entry.After, nil
}

func lateCancellationLeavesTheNextWriterAlone(t *testing.T) {
	s, j, _, _ := owner(t)
	ctx := context.Background()
	old := admit(t, s, "1")
	if _, err := cancelOn(s, ctx, old, "cancel"); err != nil {
		t.Fatal(err)
	}
	j.hook = func(w repo.JournalWrite) {
		if _, err := cancelOn(s, ctx, old, "late"); err != turn.Transition {
			t.Fatal("late cancellation reached another turn", err)
		}
	}
	next := admit(t, s, "2")
	expectCurrent(t, next, true)
	if s.unknown || j.count() != 3 {
		t.Fatal("the next admission lost its journal write")
	}
}
