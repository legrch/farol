package read

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
)

func TestAPreviewIsAdmittedReadAndHeldInThatOrder(t *testing.T) {
	w := newWorld(t)
	out, err := w.prepare()
	if err != nil || out.Until != until || out.Bytes != 4 || out.Characters != 4 {
		t.Fatal(out, err)
	}
	w.heard("admit", "read", "hold")
	// A second preview does not take the place of one that is shown.
	w.shown = id
	if _, err := w.prepare(); err != domain.ErrPreviewPending {
		t.Fatal(err)
	}
	w.heard()
}

func TestAPreviewThatNobodyShowsIsTakenBackBeforeTheNext(t *testing.T) {
	w := previewed(t)
	if _, err := w.prepare(); err != nil {
		t.Fatal(err)
	}
	w.heard("withdraw", "forget", "admit", "read", "hold")
	// One that was taken back is not held again when the next is refused.
	w.fail["admit"] = no
	if _, err := w.prepare(); err != domain.ErrNotAdmitted {
		t.Fatal(err)
	}
	w.heard("withdraw", "forget", "admit")
	if _, err := w.service.DiscardPreview(ctx, DiscardPreviewCommand{ID: id}); err != nil {
		t.Fatal(err)
	}
	w.heard("forget")
}

func TestAnAdmissionThatFailedIsNotRepeated(t *testing.T) {
	for _, row := range []struct {
		why  error
		want error
	}{{no, domain.ErrNotAdmitted}, {errLost, domain.ErrReadReview}} {
		w := newWorld(t)
		w.fail["admit"] = row.why
		if out, err := w.prepare(); out != nil || err != row.want {
			t.Error(out, err)
		}
		w.heard("admit")
	}
}

// Whatever stops the preview after its admission takes the intent back, and is
// then a refusal with the reason of its own.
func TestAPreviewThatStopsTakesItsIntentBack(t *testing.T) {
	for name, row := range map[string]struct {
		set  func(*world)
		code string
		said []string
	}{
		"refused file": {func(w *world) { w.fail["read"] = failure.New(failure.Refused, "WORKSPACE_NOT_TEXT") }, "WORKSPACE_NOT_TEXT", []string{"admit", "read", "withdraw"}},
		"unnamed read": {func(w *world) { w.fail["read"] = errLost }, unreadable, []string{"admit", "read", "withdraw"}},
		// The older task that is given up here may have left its record behind.
		"older task unknown": {func(w *world) { w.fail["hold"] = failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED") }, "CHATGPT_TASK_JOURNAL_FAILED", []string{"admit", "read", "hold", "withdraw"}},
		"unnamed hold":       {func(w *world) { w.fail["hold"] = errLost }, unheld, []string{"admit", "read", "hold", "withdraw"}},
		"lost read":          {func(w *world) { w.fail["read"] = failure.New(failure.Unknown, "WORKSPACE_LOST") }, "WORKSPACE_LOST", []string{"admit", "read", "withdraw"}},
		"too large":          {func(w *world) { w.file = peerport.ReadFile{Text: strings.Repeat("a", read.PromptLimit)} }, "CHATGPT_PROMPT_TOO_LARGE", []string{"admit", "read", "withdraw"}},
		"task not held":      {func(w *world) { w.fail["hold"] = domain.ErrReadPending }, "CHATGPT_TASK_PREVIEW_PENDING", []string{"admit", "read", "hold", "withdraw"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			row.set(w)
			out, err := w.prepare()
			if out != nil || err == nil || err.Error() != row.code || failure.Of(err) != failure.Refused {
				t.Fatal(out, err)
			}
			w.heard(row.said...)
			// Nothing is held, so the next file may be previewed.
			w.fail, w.file = map[string]error{}, peerport.ReadFile{}
			if _, err := w.prepare(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestNothingIsAdmittedBesideAnIntentThatWasNotTakenBack(t *testing.T) {
	for _, failing := range []string{"withdraw", "id"} {
		w := newWorld(t)
		w.fail["read"], w.fail[failing] = errLost, errLost
		if out, err := w.prepare(); out != nil || err != domain.ErrReadReview {
			t.Fatal(out, err)
		}
		w.said, w.fail = nil, map[string]error{"withdraw": errLost}
		if _, err := w.prepare(); err != domain.ErrReadReview {
			t.Fatal(err)
		}
		w.heard("withdraw")
		w.fail = map[string]error{}
		if _, err := w.prepare(); err != nil {
			t.Fatal(err)
		}
		w.heard("withdraw", "forget", "admit", "read", "hold")
	}
}
