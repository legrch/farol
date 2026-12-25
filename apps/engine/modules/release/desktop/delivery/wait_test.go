package delivery

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitTellsWhatMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.bring = func(_ context.Context, received func(int64)) error {
			received(1)
			time.Sleep(time.Second)
			received(2)
			time.Sleep(time.Second)
			return nil
		}
		w.open = func(context.Context) error { time.Sleep(time.Minute); return nil }
		d := w.desktop(t)
		d.found()
		began := time.Now()
		id := d.start("download", chosen)
		for _, want := range []struct {
			state, stage, received string
			by                     time.Duration
		}{
			{"running", transferring, "1", 0},
			{"running", transferring, "2", 1250 * time.Millisecond},
			{"running", verifying, "2", 2 * time.Second},
			// Nothing moves: each wait ends at its own deadline.
			{"running", verifying, "2", 12 * time.Second},
			{"running", verifying, "2", 22 * time.Second},
		} {
			got := d.next(id)
			if at := time.Since(began); got.State != want.state || text(got.Stage) != want.stage || text(got.ReceivedBytes) != want.received || at > want.by+progressEvery {
				t.Errorf("%s %s %s after %s, want %+v", got.State, text(got.Stage), text(got.ReceivedBytes), at, want)
			}
		}
		for d.next(id).State == "running" {
		}
		// A lost answer is asked for again.
		if state := d.next(id); state.State != "done" || time.Since(began) > 63*time.Second {
			t.Errorf("%+v after %s", state, time.Since(began))
		}
	})
}

func TestWaitIsForTheLastWorkAndABoundedTime(t *testing.T) {
	d := newWorld().desktop(t)
	in := func(after time.Duration) string { return strconv.FormatInt(time.Now().Add(after).UnixMilli(), 10) }
	if out := d.call("wait", map[string]any{"work": "none", "deadlineMillis": in(time.Second)}); out.Status != "refused" {
		t.Errorf("%+v", out)
	}
	first := d.start("cleanup", struct{}{})
	for _, after := range []time.Duration{-time.Second, time.Minute} {
		if out := d.call("wait", map[string]any{"work": first, "deadlineMillis": in(after)}); out.Status != "refused" {
			t.Errorf("a deadline %s away: %+v", after, out)
		}
	}
	for d.next(first).State == "running" {
	}
	d.do("cleanup", struct{}{})
	if out := d.call("wait", map[string]any{"work": first, "deadlineMillis": in(time.Second)}); out.Code != "update_delivery_other_work" {
		t.Errorf("%+v", out)
	}
}
