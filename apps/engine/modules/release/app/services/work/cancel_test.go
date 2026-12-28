package work

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func (b bench) cancel(command CancelCommand) {
	b.t.Helper()
	if _, err := b.Cancel(b.t.Context(), command); err != nil {
		b.t.Fatal(err)
	}
}

func TestCancelEndsATransferAndEveryLaterRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		id := b.start(downloading(func(ctx context.Context, c fetch) error {
			c.received(1)
			<-ctx.Done()
			return delivery.Refuse(delivery.ReadyFailed)
		}))
		synctest.Wait()
		b.cancel(CancelCommand{})
		synctest.Wait()
		b.failed(b.next(id), delivery.Cancelled, false)
		b.failed(b.end(b.start(downloading(func(context.Context, fetch) error { t.Error("it ran"); return nil }))), delivery.Cancelled, false)
		b.failed(b.end(b.start(Find(done, command{}))), delivery.Cancelled, false)
		// What needs no network still runs.
		if at := b.end(b.start(Settle(done, command{}))); at.State != Done {
			t.Errorf("%+v", at)
		}
	})
}

func TestCancelKeepsWhatIsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		id := b.start(downloading(func(ctx context.Context, _ fetch) error { <-ctx.Done(); return ctx.Err() }))
		synctest.Wait()
		b.cancel(CancelCommand{})
		b.failed(b.end(id), delivery.StagingUnknown, true)
	})
}

func TestCancelLeavesAPackageThatIsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for want, answer := range map[State]error{Done: nil, Failed: delivery.Refuse(delivery.PackageRefused)} {
			b := benchOf(t)
			judged := make(chan struct{})
			id := b.start(downloading(func(ctx context.Context, c fetch) error {
				c.verifying()
				<-judged
				return errors.Join(ctx.Err(), answer)
			}))
			synctest.Wait()
			b.cancel(CancelCommand{})
			close(judged)
			synctest.Wait()
			if at := b.next(id); at.State != want || want == Failed && at.Failure.Code != delivery.PackageRefused {
				t.Errorf("%+v %+v", at, at.Failure)
			}
		}
	})
}

// An update that begins ends the sweep for good, and nothing else. It is told so only
// when the sweep has ended.
func TestCancelOfASweepAnswersWhenItHasEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		release := make(chan struct{})
		id := b.start(sweeping(func(ctx context.Context) error { <-ctx.Done(); <-release; return ctx.Err() }))
		synctest.Wait()
		later := func() {
			t.Helper()
			if _, err := b.Begin(t.Context(), BeginCommand{Work: Sweep(done, command{})}); !errors.Is(err, ErrBusy) {
				t.Error("a later sweep:", err)
			}
		}
		// None in time, and no later sweep either.
		began := time.Now()
		if _, err := b.Cancel(t.Context(), CancelCommand{Sweep: true}); !errors.Is(err, ErrBusy) || time.Since(began) != closeBound {
			t.Error("it still runs:", err, time.Since(began))
		}
		later()
		if at := b.end(b.start(Find(done, command{}))); at.State != Done {
			t.Errorf("%+v", at)
		}
		answer := make(chan error, 1)
		go func() { _, err := b.Cancel(t.Context(), CancelCommand{Sweep: true}); answer <- err }()
		synctest.Wait()
		if len(answer) != 0 {
			t.Error("it answers before the end")
		}
		close(release)
		if err := <-answer; err != nil {
			t.Error(err)
		}
		b.failed(b.next(id), delivery.StagingUnknown, true)
		later()
	})
}

func TestCancelOfASweepEndsWithItsRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		release := make(chan struct{})
		b.start(sweeping(func(ctx context.Context) error { <-release; return ctx.Err() }))
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		began := time.Now()
		if _, err := b.Cancel(ctx, CancelCommand{Sweep: true}); !errors.Is(err, ErrBusy) || time.Since(began) != 0 {
			t.Error(err, time.Since(began))
		}
		close(release)
		synctest.Wait()
	})
}

func TestCancelWithoutASweepAnswersAtOnce(t *testing.T) {
	b := benchOf(t)
	b.cancel(CancelCommand{Sweep: true})
	if _, err := b.Begin(t.Context(), BeginCommand{Work: Sweep(done, command{})}); !errors.Is(err, ErrBusy) {
		t.Error("a sweep whose request came later:", err)
	}
}
