package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// sendPermitted is the consumer check of a turn that may be sent.
func sendPermitted(ctx context.Context, current capability.SendCurrent) error {
	return current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
}

func TestReadIntentStagedTurnTakesNoOtherTransition(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	h := admit(t, s, "1")
	staged, err := stageConversation(ctx, s, h, i, sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, true)
	writes := j.count()
	if again, err := stageConversation(ctx, s, h, i, sendPermitted); err != nil || again != staged {
		t.Fatal("exact stage replay", again, err)
	}
	changed := i
	changed.Prompt = "other"
	for name, replay := range map[string]func() (*liveConversation, error){
		"changed input": func() (*liveConversation, error) { return stageConversation(ctx, s, h, changed, sendPermitted) },
		"second create": func() (*liveConversation, error) { return createOn(s, ctx, i) },
	} {
		if c, err := replay(); c != nil || !errors.Is(err, turn.Conflict) {
			t.Fatal(name, c, err)
		}
	}
	if _, err := admitOn(s, ctx, h.fixed, strings.Repeat("b", 64)); !errors.Is(err, turn.Conflict) {
		t.Fatal("second admission in its place", err)
	}
	for name, move := range map[string]func() error{
		"enqueue": func() error { _, err := applyOn(s, ctx, h, enqueue()); return err },
		"raw send": func() error {
			_, err := sendOn(s, ctx, h, "other prompt", 100, "failure")
			return err
		},
		"send":            func() error { return staged.Send(ctx, 100) },
		"raw cancel":      func() error { _, err := cancelOn(s, ctx, h, "cancelled"); return err },
		"withdraw":        func() error { return withdrawOn(s, ctx, h) },
		"acknowledge":     func() error { return staged.acknowledge(ctx, "operation-1") },
		"events":          func() error { _, err := staged.Events(ctx, 0); return err },
		"acknowledge one": func() error { _, err := staged.AcknowledgeFrame(ctx, 1); return err },
	} {
		if err := move(); !errors.Is(err, turn.Transition) {
			t.Fatal(name, err)
		}
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
	if err != nil || view.Phase != turn.Admitted || view.HasResult || h.closed || s.unknown || j.count() != writes || len(b.prepares)+len(b.verifies)+len(b.sent) != 0 {
		t.Fatal("a refusal moved or fenced the staged turn", view, err)
	}

	if err := staged.Confirm(ctx, keepPromotion); err != nil || j.count() != writes+1 || j.writes[writes].Entry.Kind != "promote-conversation" || j.writes[writes].Entry.IntentDigest != h.digest || h.staged != nil {
		t.Fatal("confirm", err)
	}
	if err := staged.Confirm(ctx, keepPromotion); err != nil || j.count() != writes+1 {
		t.Fatal("confirm repeated its write", err)
	}
	if again, err := stageConversation(ctx, s, h, i, sendPermitted); err != nil || again != staged || j.count() != writes+1 {
		t.Fatal("confirmed replay lost its handle", again, err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := staged.Send(ctx, 100); err != nil || len(b.sent) != 1 || b.sent[0].Prompt != i.Prompt {
		t.Fatal("confirmed turn did not send", err, b.sent)
	}
}

func TestReadIntentStagedTurnKeepsRetirementUnsettled(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	if _, err := stageConversation(context.Background(), s, admit(t, s, "1"), input("1"), sendPermitted); err != nil {
		t.Fatal(err)
	}
	journal := &retirementJournal{}
	s.deps.Journal = journal
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domainlifecycle.Unsettled) || journal.retireCalls != 0 {
		t.Fatal("retired over a staged turn", err)
	}
}

func TestReadIntentStageNeedsItsCheckAndItsOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	if c, err := stageConversation(ctx, s, h, input("1"), nil); c != nil || !errors.Is(err, domainlifecycle.Invalid) || h.staged != nil {
		t.Fatal("unguarded stage", err)
	}
	created, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	if err := created.Confirm(ctx, keepPromotion); !errors.Is(err, turn.Transition) {
		t.Fatal("an ordinary conversation was confirmed", err)
	}
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Confirm(ctx, nil); !errors.Is(err, domainlifecycle.Invalid) || h.staged == nil {
		t.Fatal("unanswerable confirmation", err)
	}
	forged := *staged
	if err := forged.Confirm(ctx, keepPromotion); !errors.Is(err, turn.Transition) {
		t.Fatal("a copy was confirmed", err)
	}
	var absent *liveConversation
	if err := absent.Confirm(ctx, keepPromotion); !errors.Is(err, domainlifecycle.Invalid) || j.count() != writes {
		t.Fatal(err)
	}
}

func TestReadIntentConfirmRefusalsWriteNothing(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		arrange func(*Capability)
		ctx     context.Context
		want    error
	}{
		"caller left": {func(*Capability) {}, cancelled, domainlifecycle.Cancelled},
		"frozen": {func(s *Capability) {
			if err := freezeOn(s, context.Background()); err != nil {
				t.Fatal(err)
			}
		}, context.Background(), domainlifecycle.Frozen},
		"writer busy": {func(s *Capability) { s.pending = &mutation{} }, context.Background(), domainlifecycle.Busy},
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
					if _, err := cancelOn(s, ctx, other.handle, other.handle.fixed.OperationID); !errors.Is(err, domainlifecycle.Unsettled) {
						t.Error(err)
					}
					return fault == "fenced kept"
				}
			}
			if err := staged.Confirm(ctx, live); !errors.Is(err, domainlifecycle.Unsettled) {
				t.Fatal("lost write confirmed", err)
			}
			writes := j.count()
			j.fault = ""
			if err := staged.Confirm(ctx, keepPromotion); !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes || h.conversation != nil {
				t.Fatal("lost write repeated", err)
			}
			if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes {
				t.Fatal("unknown owner answered a transition", err)
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domainlifecycle.Unsettled) || len(b.prepares) != 0 {
				t.Fatal(err)
			}
		})
	}
}

// Confirm asks its consumer between the queueing write and publication, with
// the writer held and the gate free. Either answer is final: no preparation ever
// sees a turn that was refused.
func TestReadIntentConfirmHoldsTheWriterUntilItsConsumerAnswers(t *testing.T) {
	for name, keep := range map[string]bool{"kept": true, "refused": false} {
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
				if _, err := prepareOn(s, ctx, 100); !errors.Is(err, domainlifecycle.Busy) {
					t.Error("preparation before the answer", err)
				}
				if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, turn.Transition) || s.unknown {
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
				if err != nil || prepared.Lease.Identity.OperationID != own.handle.fixed.OperationID {
					t.Fatal(prepared, err)
				}
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, turn.NotFound) {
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

func (r *recordingJournal) Commit(ctx context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	r.contexts = append(r.contexts, ctx)
	return r.journalFixture.Commit(ctx, w)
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
	j.hook = func(repo.JournalWrite) { cancel() }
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
