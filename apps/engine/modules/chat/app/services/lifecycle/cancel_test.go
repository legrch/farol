package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestPendingWriteWithdrawsBeforeIOAndLateCommitCannotUndoCancel(t *testing.T) {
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
	go func() { _, err := applyOn(s, context.Background(), h, Change{Action: Enqueue}); done <- err }()
	<-entered
	expectUnavailable(t, h)
	if view, err := s.queue.Snapshot(identity(h.fixed)); err != nil || view.Phase != turn.Admitted {
		t.Fatal("uncommitted candidate published", view, err)
	}
	if _, err := applyOn(s, context.Background(), h, Change{Action: Enqueue}); !errors.Is(err, Busy) {
		t.Fatal("parallel journal writer", err)
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, Unsettled) {
		t.Fatal("pending cancel became settled absence", err)
	}
	close(release)
	if err := <-done; !errors.Is(err, Unsettled) {
		t.Fatal("late commit won", err)
	}
	expectUnavailable(t, h)
	if j.count() != 2 || s.revision != 1 {
		t.Fatal("late commit changed live revision")
	}
	if _, err := admitOn(s, context.Background(), route("1"), intentDigest); !errors.Is(err, Unsettled) {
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
				applyOK(t, s, h, Change{Action: Acknowledge, ResultID: "cancel"})
				applyOK(t, s, h, Change{Action: Settle, Quiescence: turn.QuiescenceEvidence{Binding: binding, ResultID: "cancel", Sequence: 1, Confirmed: true}})
				applyOK(t, s, h, Change{Action: Release, Reservation: binding.Reservation})
			}
		})
	}
}

func cancelOn(s *Service, ctx context.Context, h *Handle, resultID string) (*turn.Snapshot, error) {
	r, err := s.Cancel(ctx, CancelCommand{Admission: h, ResultID: resultID})
	if r == nil {
		return nil, err
	}
	return &r.Turn, err
}
