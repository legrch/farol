package work

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestCloseStopsEveryWorkAndJoinsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if _, err := service().Close(t.Context(), CloseCommand{}); err != nil {
			t.Fatal("nothing to stop:", err)
		}
		b := benchOf(t)
		ended := make(chan string, 2)
		b.start(downloading(func(ctx context.Context, c fetch) error {
			c.verifying()
			<-ctx.Done()
			time.Sleep(time.Second)
			ended <- "download"
			return ctx.Err()
		}))
		aside := b.start(sweeping(func(ctx context.Context) error { <-ctx.Done(); ended <- "sweep"; return ctx.Err() }))
		synctest.Wait()
		if _, err := b.Close(t.Context(), CloseCommand{}); err != nil || len(ended) != 2 {
			t.Error(err, len(ended))
		}
		b.failed(b.next(aside), delivery.StagingUnknown, true)
		for name, task := range all(done) {
			if _, err := b.Begin(t.Context(), BeginCommand{Work: task}); !errors.Is(err, ErrBusy) {
				t.Error("work after the end:", name, err)
			}
		}
	})
}

func TestCloseDoesNotWaitForever(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := benchOf(t)
		release := make(chan struct{})
		b.start(downloading(func(context.Context, fetch) error { <-release; return errors.New("late") }))
		began := time.Now()
		if _, err := b.Close(t.Context(), CloseCommand{}); !errors.Is(err, ErrStillWorking) || time.Since(began) != closeBound {
			t.Error(err, time.Since(began))
		}
		close(release)
	})
}
