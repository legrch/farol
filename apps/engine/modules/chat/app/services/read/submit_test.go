package read

import (
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func TestASendIsJudgedResolvedPromotedAndSentOnce(t *testing.T) {
	w := approved(t)
	out, err := w.submit(true)
	if err != nil || out.Code != "" || out.Dropped || *out.Started != (Started{
		Turn:    running,
		Capture: capture,
	}) {
		t.Fatal(out, err)
	}
	w.heard("judge", "resolve", "choose", "promote", "send")
	// From here on the preview is neither sent again nor withdrawn.
	if out, err := w.submit(true); out != nil || err != domain.ErrConversationUnconfirmed {
		t.Fatal(out, err)
	}
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *out != (DiscardPreviewResult{
		ID:   id,
		Next: "blocked",
		Code: domain.ErrConversationRefused.Code(),
	}) {
		t.Fatal(err)
	}
	if err := w.approve(); err != domain.ErrAccountUnconfirmed {
		t.Fatal(err)
	}
	w.heard()
	// The next file may be previewed.
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
}

// Both page steps would outlast the answer, so the next question sends it.
func TestATurnThatWasSlowToQueueIsNotSentByTheSameCommand(t *testing.T) {
	w := approved(t)
	w.slow = uint64(budget.Milliseconds()) + 1
	if out, err := w.submit(true); err != nil || out.Started == nil {
		t.Fatal(out, err)
	}
	w.heard("judge", "resolve", "choose", "promote")
}

func TestAPreviewThatMayNotBeSentStartsNothing(t *testing.T) {
	for name, row := range map[string]struct {
		set     func(*world)
		saved   bool
		code    string
		dropped bool
		said    []string
	}{
		"stays": {func(w *world) { w.over = task.Verdict{Code: "SETTINGS_UNAVAILABLE"} }, true, "SETTINGS_UNAVAILABLE", false, []string{"judge"}},
		"is over": {func(w *world) {
			w.over = task.Verdict{
				Code: "CHATGPT_TASK_PREVIEW_EXPIRED",
				Drop: true,
			}
		}, true, "CHATGPT_TASK_PREVIEW_EXPIRED", true, []string{"judge", "withdraw", "forget"}},
		"other conversation": {func(*world) {}, false, "CHATGPT_TASK_PREVIEW_EXPIRED", true, []string{"judge", "withdraw", "forget"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := approved(t)
			row.set(w)
			out, err := w.submit(row.saved)
			if err != nil || *out != (SubmitPreviewResult{
				Code:    row.code,
				Dropped: row.dropped,
			}) {
				t.Fatal(out, err)
			}
			w.heard(row.said...)
		})
	}
}

func TestAnUnansweredJudgementStartsNothingAndKeepsThePreview(t *testing.T) {
	w := approved(t)
	w.fail["judge"] = no
	if out, err := w.submit(true); out != nil || err != no {
		t.Fatal(out, err)
	}
	delete(w.fail, "judge")
	if out, err := w.submit(true); err != nil || out.Started == nil {
		t.Fatal(out, err)
	}
}

func TestADropWhoseIntentStayedIsUnknown(t *testing.T) {
	w := approved(t)
	w.fail["withdraw"] = errLost
	if out, err := w.submit(false); out != nil || err != domain.ErrReadReview {
		t.Fatal(out, err)
	}
}

// A discard that did not reach the intent leaves it admitted, and the owner of
// the preview still gave it up.
func TestAPreviewThatWasGivenUpIsNeverSent(t *testing.T) {
	w := approved(t)
	w.fail["id"] = errLost
	if out, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || out.Next != "again" {
		t.Fatal(out, err)
	}
	w.fail["id"], w.said = nil, nil
	if out, err := w.submit(true); out != nil || err != domain.ErrReadReview {
		t.Fatal(out, err)
	}
	w.heard()
}

func TestNothingIsSentWithoutAnApprovedAccount(t *testing.T) {
	w := previewed(t)
	for range 2 {
		if out, err := w.submit(true); err != nil || out.Code != domain.ErrAccountUnconfirmed.Code() || out.Dropped {
			t.Fatal(out, err)
		}
		w.heard("judge")
		w.fail["approve"] = errLost
		_ = w.approve()
		w.said = nil
	}
	// Nor with one the owner was never shown as approved.
	w = approved(t)
	w.unseen = true
	if out, err := w.submit(true); err != nil || out.Code != domain.ErrAccountUnconfirmed.Code() || out.Dropped {
		t.Fatal(out, err)
	}
	w.heard("judge")
}

// A preview whose model or promotion was refused, or that met a busy Chat, was
// given to no turn: it may be discarded or sent again. Every other failure leaves
// it to its Send.
func TestWhatARefusedStartLeaves(t *testing.T) {
	for name, row := range map[string]struct {
		set       func(*world)
		code      string
		unknown   bool
		discarded error
		again     bool
	}{
		"model refused":     {func(w *world) { w.fail["resolve"] = no }, domain.ErrConversationRefused.Code(), false, nil, true},
		"model unknown":     {func(w *world) { w.fail["resolve"] = errLost }, domain.ErrConversationUnconfirmed.Code(), true, domain.ErrConversationRefused, false},
		"model not shown":   {func(w *world) { w.wrong = true }, domain.ErrConversationRefused.Code(), false, nil, true},
		"no model":          {func(w *world) { w.fail["choose"] = errLost }, domain.ErrConversationRefused.Code(), false, nil, true},
		"no operation":      {func(w *world) { w.fail["id"] = errLost }, domain.ErrConversationRefused.Code(), false, nil, true},
		"chat busy":         {func(w *world) { w.busy, w.fail["promote"] = true, no }, domain.ErrConversationBusy.Code(), false, nil, true},
		"promotion refused": {func(w *world) { w.fail["promote"] = no }, domain.ErrConversationRefused.Code(), false, nil, true},
		"promotion unknown": {func(w *world) { w.fail["promote"] = errLost }, domain.ErrConversationUnconfirmed.Code(), true, domain.ErrConversationRefused, false},
		"send unknown":      {func(w *world) { w.fail["send"] = errLost }, domain.ErrConversationUnconfirmed.Code(), true, domain.ErrConversationRefused, false},
	} {
		t.Run(name, func(t *testing.T) {
			for _, next := range []string{"discard", "submit"} {
				w := approved(t)
				row.set(w)
				out, err := w.submit(true)
				if row.unknown {
					if out != nil || err == nil || err.Error() != row.code || failure.Of(err) != failure.Unknown {
						t.Fatal(out, err)
					}
				} else if err != nil || *out != (SubmitPreviewResult{Code: row.code}) {
					t.Fatal(out, err)
				}
				w.fail, w.busy, w.wrong, w.said = map[string]error{}, false, false, nil
				if next == "discard" {
					want := DiscardPreviewResult{
						ID:   id,
						Next: "discarded",
					}
					if row.discarded != nil {
						want.Next, want.Code = "blocked", row.discarded.Error()
					}
					if got, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil || *got != want {
						t.Fatal(got, err)
					}
				} else if out, err := w.submit(true); row.again && (err != nil || out.Started == nil) || !row.again && (out != nil || err != domain.ErrConversationUnconfirmed) {
					t.Fatal(out, err)
				}
			}
		})
	}
}

func TestAnotherPreviewIsNotSent(t *testing.T) {
	w := newWorld(t)
	if out, err := w.submit(true); err != nil || out.Code != domain.ErrPreviewAbsent.Code() || out.Dropped {
		t.Fatal(out, err)
	}
	w.heard()
}

// The turn has ended without a message: that is known, and told as not sent.
func TestASendThatWasNotHandedOutIsNotUnknown(t *testing.T) {
	w := approved(t)
	w.fail["send"] = clientport.ErrNotHandedOut
	if out, err := w.submit(true); err != nil || out.Started == nil {
		t.Fatal(out, err)
	}
}

// A mixed failure can carry the writer's busy refusal and still have an
// uncertain effect. A second click must not ask for another promotion.
func TestBusyCannotOverrideUnknownPromotion(t *testing.T) {
	w := approved(t)
	w.busy = true
	w.fail["promote"] = failure.Wrap(failure.Refused, domain.ErrConversationBusy.Code(), domain.ErrConversationUnconfirmed)
	for range 2 {
		if out, err := w.submit(true); out != nil || failure.Of(err) != failure.Unknown || err.Error() != domain.ErrConversationUnconfirmed.Code() {
			t.Fatal(out, err)
		}
	}
	w.heard("judge", "resolve", "choose", "promote")
}

func TestOnlyANewClickAfterRefusalQueuesAndSends(t *testing.T) {
	for _, busy := range []bool{false, true} {
		w := approved(t)
		w.busy, w.fail["promote"] = busy, no
		if out, err := w.submit(true); err != nil || out.Started != nil || out.Dropped {
			t.Fatal(out, err)
		}
		w.heard("judge", "resolve", "choose", "promote")
		w.busy, w.fail["promote"] = false, nil
		if out, err := w.submit(true); err != nil || out.Started == nil {
			t.Fatal(out, err)
		}
		if out, err := w.submit(true); out != nil || err != domain.ErrConversationUnconfirmed {
			t.Fatal(out, err)
		}
		w.heard("judge", "resolve", "choose", "promote", "send")
	}
}
