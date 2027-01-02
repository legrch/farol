package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// sendPermitted is the consumer check of a turn that may be sent.
func sendPermitted(ctx context.Context, current capabilityport.SendCurrent) error {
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
		if c, err := replay(); c != nil || !errors.Is(err, domain.ErrTurnConflict) {
			t.Fatal(name, c, err)
		}
	}
	if _, err := admitOn(s, ctx, h.fixed, strings.Repeat("b", 64)); !errors.Is(err, domain.ErrTurnConflict) {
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
		if err := move(); !errors.Is(err, domain.ErrTurnTransition) {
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
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || journal.retireCalls != 0 {
		t.Fatal("retired over a staged turn", err)
	}
}

func TestReadIntentStageNeedsItsCheckAndItsOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	if c, err := stageConversation(ctx, s, h, input("1"), nil); c != nil || !errors.Is(err, domain.ErrLifecycleInvalid) || h.staged != nil {
		t.Fatal("unguarded stage", err)
	}
	created, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	if err := created.Confirm(ctx, keepPromotion); !errors.Is(err, domain.ErrTurnTransition) {
		t.Fatal("an ordinary conversation was confirmed", err)
	}
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Confirm(ctx, nil); !errors.Is(err, domain.ErrLifecycleInvalid) || h.staged == nil {
		t.Fatal("unanswerable confirmation", err)
	}
	forged := *staged
	if err := forged.Confirm(ctx, keepPromotion); !errors.Is(err, domain.ErrTurnTransition) {
		t.Fatal("a copy was confirmed", err)
	}
	var absent *liveConversation
	if err := absent.Confirm(ctx, keepPromotion); !errors.Is(err, domain.ErrLifecycleInvalid) || j.count() != writes {
		t.Fatal(err)
	}
}
