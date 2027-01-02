package lifecycle

import (
	"context"
	"errors"
	"math"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestIntentCommitPrecedesEachEffectAndAdmissionRemainsWithdrawn(t *testing.T) {
	s, j, b, _ := holder(t)
	h := admit(t, s, "1")
	applyOK(t, s, h, enqueue())
	b.prepareHook = func(r browser.PrepareCommand) {
		expectUnavailable(t, h)
		if j.count() != 3 || j.writes[2].Entry.Effect != "prepare" || j.writes[2].Entry.After.Reservation != s.pending.entry.After.Reservation {
			t.Fatal("prepare before durable intent")
		}
		if r.Lease.Identity.TaskID != h.fixed.TaskID {
			t.Fatal("wrong lease")
		}
	}
	if _, err := prepareOn(s, context.Background(), 1000); err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, true)
	b.sendHook = func(r browser.SendCommand) {
		expectUnavailable(t, h)
		last := j.writes[len(j.writes)-1]
		if last.Entry.Effect != "send" || !last.Entry.After.SendIntent || r.IntentDigest != intentDigest || r.Prompt != "fixture private prompt" {
			t.Fatal("send before durable exact intent")
		}
	}
	view, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "lost-result")
	if err != nil || view.Phase != turn.Running || view.Accepted {
		t.Fatal("submitted equated with accepted", view, err)
	}
	expectCurrent(t, h, true)
	if _, err := sendOn(s, context.Background(), h, "fixture private prompt", 1000, "lost-result"); !errors.Is(err, domain.ErrTurnTransition) {
		t.Fatal("repeated send", err)
	}
	if _, sends := b.counts(); sends != 1 {
		t.Fatal("native Send repeated")
	}
}

func TestJournalFailureStopsBrowserBeforeEffect(t *testing.T) {
	for _, operation := range []string{"prepare", "send"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, _ := holder(t)
			h := admit(t, s, "1")
			if operation == "send" {
				prepared(t, s, h)
			} else {
				applyOK(t, s, h, enqueue())
			}
			prepares, sends := b.counts()
			j.fault = "error"
			var err error
			if operation == "send" {
				_, err = sendOn(s, context.Background(), h, "prompt", 1000, "lost")
			} else {
				_, err = prepareOn(s, context.Background(), 1000)
			}
			if !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			p2, s2 := b.counts()
			if p2 != prepares || s2 != sends {
				t.Fatal("effect after unknown intent")
			}
			expectUnavailable(t, h)
		})
	}
}

func TestCancelledJournalReplyAndRevisionExhaustionFailClosed(t *testing.T) {
	t.Run("original handle replaced", commitCannotPublishAfterTheOriginalHandleIsReplaced)

	s, j, _, _ := holder(t)
	h := admit(t, s, "1")
	ctx, cancel := context.WithCancel(context.Background())
	j.hook = func(repoport.JournalWrite) { cancel() }
	if _, err := applyOn(s, ctx, h, enqueue()); !errors.Is(err, domain.ErrLifecycleCancelled) {
		t.Fatal(err)
	}
	expectUnavailable(t, h)
	for _, c := range []struct {
		name     string
		revision uint64
		fence    uint64
	}{{"fence exhausted", 1, math.MaxUint64}, {"revision exhausted", math.MaxUint64, 0}} {
		t.Run(c.name, func(t *testing.T) {
			s, j, _, _ := holder(t)
			h := admit(t, s, "1")
			s.revision, s.fence = c.revision, c.fence
			j.hook = func(repoport.JournalWrite) { t.Fatal("journal write after counter exhaustion") }
			if _, err := applyOn(s, context.Background(), h, enqueue()); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("counter wrapped", err)
			}
			if !s.unknown || s.pending != nil {
				t.Fatal("exhaustion not refused before staging", s.unknown, s.pending != nil)
			}
		})
	}
}

func TestUnknownSettlementJournalCannotRestorePositiveAfterKnownEffect(t *testing.T) {
	for _, operation := range []string{"prepare", "send", "finish", "cancel"} {
		t.Run(operation, func(t *testing.T) {
			s, j, b, r := holder(t)
			h := admit(t, s, "1")
			var binding turn.Binding
			switch operation {
			case "prepare":
				applyOK(t, s, h, enqueue())
				b.prepareHook = func(browser.PrepareCommand) { j.fault = "error" }
			case "send":
				binding = prepared(t, s, h)
				b.sendHook = func(browser.SendCommand) { j.fault = "error" }
			case "finish":
				binding = running(t, s, h)
				r.hook = func(repoport.RetainResultParams) { j.fault = "error" }
			case "cancel":
				j.fault = "error"
			}
			var err error
			switch operation {
			case "prepare":
				_, err = prepareOn(s, context.Background(), 1000)
			case "send":
				_, err = sendOn(s, context.Background(), h, "prompt", 1000, "failed")
			case "finish":
				_, err = finishOn(s, context.Background(), h, binding, turn.Result{
					ID:      "result",
					Outcome: turn.Completed,
					Code:    "COMPLETED",
				}, []byte("answer"))
			case "cancel":
				_, err = cancelOn(s, context.Background(), h, "cancel")
			}
			if !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal(err)
			}
			expectUnavailable(t, h)
			writes := j.count()
			if _, err := cancelOn(s, context.Background(), h, "second-cancel"); !errors.Is(err, domain.ErrLifecycleUnsettled) || j.count() != writes {
				t.Fatal("unknown settlement retried", err)
			}
		})
	}
}

func commitCannotPublishAfterTheOriginalHandleIsReplaced(t *testing.T) {
	s, j, _, _ := holder(t)
	h := admit(t, s, "1")
	copy := *h
	j.hook = func(repoport.JournalWrite) { s.handles[h.fixed.OperationID] = &copy }
	if _, err := h.transition(context.Background(), enqueue()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("the late receipt published over another handle", err)
	}
	if s.handles[h.fixed.OperationID] != &copy || !s.unknown || s.revision != 1 || j.count() != 2 {
		t.Fatal("the old writer reclaimed its slot")
	}
}
