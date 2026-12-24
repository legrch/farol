package route

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestSummarizeExcludesATurnOfItsThread(t *testing.T) {
	w := newWorld(t)
	summary, err := w.service.Summarize(ctx, SummarizeCommand{"t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.service.Summarize(ctx, SummarizeCommand{"t"}); !errors.Is(err, turn.SummaryBusy) {
		t.Fatal(err)
	}
	got := w.admitted("t", "a")
	if _, err := w.service.Begin(ctx, BeginCommand{got.Turn}); !errors.Is(err, turn.ThreadBusy) || len(w.tasks.seen()) != 0 {
		t.Fatal(err)
	}
	w.service.Summarized(ctx, SummarizedCommand{"t", summary.Summary})
	w.started("t", "b")
	if _, err := w.service.Summarize(ctx, SummarizeCommand{"t"}); !errors.Is(err, turn.SummaryBusy) {
		t.Fatal(err)
	}
}
