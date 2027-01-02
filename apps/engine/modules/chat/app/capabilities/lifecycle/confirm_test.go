package lifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestReadIntentConfirmRefusalsWriteNothing(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		arrange func(*Capability)
		ctx     context.Context
		want    error
	}{
		"caller left": {func(*Capability) {}, cancelled, domain.ErrLifecycleCancelled},
		"frozen": {func(s *Capability) {
			if err := freezeOn(s, context.Background()); err != nil {
				t.Fatal(err)
			}
		}, context.Background(), domain.ErrLifecycleFrozen},
		"writer busy": {func(s *Capability) { s.pending = &mutation{} }, context.Background(), domain.ErrLifecycleBusy},
	} {
		s, _, j, _ := conversationOwner(t)
		h := admit(t, s, "1")
		staged, err := stageConversation(context.Background(), s, h, input("1"), sendPermitted)
		if err != nil {
			t.Fatal(err)
		}
		writes := j.count()
		c.arrange(s)
		asked := func() bool { t.Error(name, "asked without a write"); return true }
		if err := staged.Confirm(c.ctx, asked); !errors.Is(err, c.want) || j.count() != writes || s.unknown || h.conversation != nil {
			t.Fatal(name, err)
		}
	}
}

func TestReadIntentLostConfirmationStaysFencedAndIsNeverRepeated(t *testing.T) {
	for _, fault := range []string{"queueing error", "queueing nil", "cancel error", "cancel nil", "fenced kept", "fenced refused"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			h := admit(t, s, "1")
			other, err := createOn(s, ctx, input("2"))
			if err != nil {
				t.Fatal(err)
			}
			staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
			if err != nil {
				t.Fatal(err)
			}
			live := func() bool { return false }
			switch fault {
			case "queueing error":
				j.fault = "error"
			case "queueing nil":
				j.fault = "nil"
			case "cancel error":
				live = func() bool { j.fault = "error"; return false }
			case "cancel nil":
				live = func() bool { j.fault = "nil"; return false }
			default:
				// Another conversation's Cancel overtakes the held writer.
				live = func() bool {
					if _, err := cancelOn(s, ctx, other.handle, other.handle.fixed.OperationID); !errors.Is(err, domain.ErrLifecycleUnsettled) {
						t.Error(err)
					}
					return fault == "fenced kept"
				}
			}
			if err := staged.Confirm(ctx, live); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("lost write confirmed", err)
			}
			writes := j.count()
			j.fault = ""
			if err := staged.Confirm(ctx, keepPromotion); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != writes || h.conversation != nil {
				t.Fatal("lost write repeated", err)
			}
			if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != writes {
				t.Fatal("unknown owner answered a transition", err)
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domain.ErrLifecycleUnsettled) || len(b.prepares) != 0 {
				t.Fatal(err)
			}
		})
	}
}

// Confirm asks its consumer between the queueing write and publication, with
// the writer held and the gate free. Either answer is final: no preparation ever
// sees a turn that was refused.
func TestReadIntentConfirmHoldsTheWriterUntilItsConsumerAnswers(t *testing.T) {
	for name, keep := range map[string]bool{
		"kept":    true,
		"refused": false,
	} {
		t.Run(name, func(t *testing.T) {
			s, _, j, _ := conversationOwner(t)
			ctx := context.Background()
			h := admit(t, s, "1")
			earlier, err := createOn(s, ctx, input("2"))
			if err != nil {
				t.Fatal(err)
			}
			staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
			if err != nil {
				t.Fatal(err)
			}
			writes, asked := j.count(), 0
			live := func() bool {
				asked++
				if j.count() != writes+1 {
					t.Error("asked before the queueing was written")
				}
				// A held gate would deadlock here.
				if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domain.ErrLifecycleBusy) {
					t.Error("preparation before the answer", err)
				}
				if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, domain.ErrTurnTransition) || s.unknown {
					t.Error("unpublished turn moved", err)
				}
				return keep
			}
			if err := staged.Confirm(ctx, live); err != nil || asked != 1 || s.pending != nil || h.staged != nil {
				t.Fatal(err, asked)
			}
			if err := staged.Confirm(ctx, live); err != nil || asked != 1 {
				t.Fatal("known writes repeated", err, asked)
			}
			want := []*liveConversation{earlier, staged}
			if !keep {
				want = want[:1]
				entry := j.writes[writes+1].Entry
				if j.count() != writes+2 || entry.Kind != "cancel" || !entry.Closed || entry.Before != j.writes[writes].Entry.After || entry.After.Result.Code != "NOT_DISPATCHED" || !h.closed {
					t.Fatalf("%+v", entry)
				}
				result, err := staged.Result(ctx)
				if err != nil || result.Outcome != string(turn.CancelledOutcome) || result.Code != "NOT_DISPATCHED" {
					t.Fatal(result, err)
				}
				if _, err := staged.Events(ctx, 0); err != nil {
					t.Fatal(err)
				}
			} else if j.count() != writes+1 {
				t.Fatal("writes", j.count()-writes)
			}
			for _, own := range want {
				prepared, err := prepareOn(s, ctx, 100)
				if err != nil || prepared.Reservation.Identity.OperationID != own.handle.fixed.OperationID {
					t.Fatal(prepared, err)
				}
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domain.ErrTurnNotFound) {
				t.Fatal("an unexpected turn was queued", err)
			}
		})
	}
}

// recordingJournal keeps the context of each write.
type recordingJournal struct {
	*journalFixture
	contexts []context.Context
}

func (r *recordingJournal) CommitJournal(ctx context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	r.contexts = append(r.contexts, ctx)
	return r.journalFixture.CommitJournal(ctx, w)
}

// A caller that leaves during the queueing write fences nothing: neither entry
// gets its deadline or its cancellation, and live is what sees it gone.
func TestReadIntentConfirmWritesOutliveTheirCaller(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h := admit(t, s, "1")
	staged, err := stageConversation(context.Background(), s, h, input("1"), sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	recorded := &recordingJournal{journalFixture: j}
	s.deps.Journal = recorded
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	j.hook = func(repoport.JournalWrite) { cancel() }
	if err := staged.Confirm(ctx, func() bool { return ctx.Err() == nil }); err != nil || s.unknown || len(recorded.contexts) != 2 {
		t.Fatal(err, s.unknown, len(recorded.contexts))
	}
	for _, written := range recorded.contexts {
		if _, bounded := written.Deadline(); bounded || written.Done() != nil || written.Err() != nil {
			t.Fatal("the caller reached a write")
		}
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || view.Phase != turn.Cancelled {
		t.Fatal(view, err)
	}
}
