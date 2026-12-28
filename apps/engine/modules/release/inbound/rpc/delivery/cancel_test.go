package delivery

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestCancelEndsATransferAndEveryLaterRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.bring = func(ctx context.Context, received func(int64)) error {
			received(1)
			<-ctx.Done()
			return download.Refuse(selection.Interrupted, download.ReasonCancelled)
		}
		d := w.desktop(t)
		d.found()
		id := d.start("download", chosen)
		synctest.Wait()
		if out := d.call("cancel", struct{}{}); out.Status != "ok" {
			t.Fatalf("%+v", out)
		}
		synctest.Wait()
		failed(t, d.next(id), delivery.Cancelled, false)
		failed(t, d.do("find", installed), delivery.Cancelled, false)
		// What needs no network still runs.
		if state := d.do("settle", starting); state.State != "done" {
			t.Errorf("%+v", state)
		}
	})
}

func TestCancelLeavesAPackageThatIsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		judged := make(chan struct{})
		w.open = func(ctx context.Context) error {
			<-judged
			return ctx.Err()
		}
		d := w.desktop(t)
		d.found()
		id := d.start("download", chosen)
		synctest.Wait()
		d.call("cancel", struct{}{})
		close(judged)
		synctest.Wait()
		if state := d.next(id); state.State != "done" {
			t.Errorf("%+v %s", state, text(state.Code))
		}
	})
}

// An update that begins ends the sweep for good, and nothing else. It is told so only
// when the sweep has ended.
func TestCancelOfASweepAnswersWhenItHasEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.look = begun
		release := make(chan struct{})
		w.whole = func(ctx context.Context) error { <-ctx.Done(); <-release; return ctx.Err() }
		d := w.desktop(t)
		// The desktop may never learn that this began.
		id := d.start("sweep", sweeping)
		synctest.Wait()
		if out := d.call("cancel", map[string]any{"kind": "find"}); out.Code != "invalid_ingress_request" {
			t.Errorf("%+v", out)
		}
		// None in time, and no later sweep either.
		if out := d.call("cancel", map[string]any{"kind": "sweep"}); out.Code != "update_delivery_busy" {
			t.Errorf("it still runs: %+v", out)
		}
		if out := d.call("begin", map[string]any{"kind": "sweep", "root": root, "body": sweeping}); out.Code != "update_delivery_busy" {
			t.Errorf("a later sweep: %+v", out)
		}
		d.found()
		answer := make(chan string, 1)
		go func() { answer <- d.call("cancel", map[string]any{"kind": "sweep"}).Status }()
		synctest.Wait()
		if len(answer) != 0 {
			t.Error("it answers before the end")
		}
		close(release)
		if got := <-answer; got != "ok" {
			t.Error(got)
		}
		failed(t, d.next(id), delivery.StagingUnknown, true)
		if out := d.call("begin", map[string]any{"kind": "sweep", "root": root, "body": sweeping}); out.Code != "update_delivery_busy" {
			t.Errorf("a later sweep: %+v", out)
		}
	})
}

func TestCancelOfASweepEndsWithItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.look = begun
		release := make(chan struct{})
		w.whole = func(ctx context.Context) error { <-release; return ctx.Err() }
		d := w.desktop(t)
		d.start("sweep", sweeping)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		began := time.Now()
		if _, err := d.works.Cancel(ctx, work.CancelCommand{Sweep: true}); !errors.Is(err, work.ErrBusy) || time.Since(began) != 0 {
			t.Error(err)
		}
		close(release)
		synctest.Wait()
	})
}

func TestCancelWithoutASweepAnswersAtOnce(t *testing.T) {
	d := newWorld().desktop(t)
	if out := d.call("cancel", map[string]any{"kind": "sweep"}); out.Status != "ok" || string(out.Data) != "{}" {
		t.Errorf("%+v", out)
	}
	if out := d.call("begin", map[string]any{"kind": "sweep", "root": root, "body": sweeping}); out.Code != "update_delivery_busy" {
		t.Errorf("a sweep whose request came later: %+v", out)
	}
}
