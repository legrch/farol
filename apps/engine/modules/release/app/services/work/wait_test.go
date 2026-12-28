package work

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitTellsWhatMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		began := time.Now()
		id := b.start(downloading(func(_ context.Context, c fetch) error {
			c.received(1)
			time.Sleep(time.Second)
			c.received(2)
			time.Sleep(time.Second)
			c.verifying()
			time.Sleep(time.Minute)
			return nil
		}))
		next := func() *WaitResult {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			at, err := b.Wait(ctx, WaitQuery{Work: id})
			if err != nil {
				t.Fatal(err)
			}
			return at
		}
		for _, want := range []struct {
			stage    Stage
			received int64
			by       time.Duration
		}{
			{Transferring, 1, 0},
			{Transferring, 2, 1250 * time.Millisecond},
			{Verifying, 2, 2 * time.Second},
			// Nothing moves: each wait ends at its own deadline.
			{Verifying, 2, 12 * time.Second},
			{Verifying, 2, 22 * time.Second},
		} {
			got := next()
			if at := time.Since(began); got.State != Running || got.Stage != want.stage || got.Received != want.received || at > want.by+progressEvery {
				t.Errorf("%+v after %s, want %+v", got, at, want)
			}
		}
		for next().State == Running {
		}
		// A lost answer is asked for again.
		if got := next(); got.State != Done || time.Since(began) > 63*time.Second {
			t.Errorf("%+v after %s", got, time.Since(began))
		}
	})
}

func TestWaitIsForTheLastWorkOfItsLine(t *testing.T) {
	b := benchOf(t)
	first, aside := b.start(Settle(done, command{"1"})), b.start(Sweep(done, command{"s"}))
	b.end(first)
	second := b.start(Settle(done, command{"2"}))
	if at := b.end(second); at.Result.(*result).of != "2" {
		t.Errorf("%+v", at)
	}
	if at := b.end(aside); at.Result.(*result).of != "s" {
		t.Errorf("%+v", at)
	}
	for _, id := range []string{first, "none", ""} {
		if at, err := b.Wait(t.Context(), WaitQuery{Work: id}); at != nil || !errors.Is(err, ErrOtherWork) {
			t.Errorf("%q: %+v %v", id, at, err)
		}
	}
}
