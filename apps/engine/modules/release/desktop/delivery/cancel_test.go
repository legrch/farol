package delivery

import (
	"context"
	"testing"
	"testing/synctest"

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
		if state := d.do("cleanup", struct{}{}); state.State != "done" {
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

// An update that begins ends the sweep at once and for good, and nothing else.
func TestCancelOfASweepEndsItAndEveryLaterOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.look = begun
		w.whole = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		d := w.desktop(t)
		id := d.start("sweep", sweeping)
		synctest.Wait()
		if out := d.call("cancel", map[string]any{"kind": "find"}); out.Code != "invalid_ingress_request" {
			t.Errorf("%+v", out)
		}
		if out := d.call("cancel", map[string]any{"kind": "sweep"}); out.Status != "ok" {
			t.Fatalf("%+v", out)
		}
		synctest.Wait()
		failed(t, d.next(id), delivery.StagingUnknown, true)
		if out := d.call("begin", map[string]any{"kind": "sweep", "root": root, "body": sweeping}); out.Code != "update_delivery_busy" {
			t.Errorf("a later sweep: %+v", out)
		}
		d.found()
	})
}
