package update

import (
	"context"
	"errors"
	"testing"
	"time"

	rules "github.com/legrch/farol/modules/release/domain/update"
)

// consumer waits in Next and returns once it is waiting.
func (f *fixture) consumer(ctx context.Context) <-chan error {
	f.t.Helper()
	waiting := &watched{Context: ctx, waiting: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := f.service.Next(waiting, NextCommand{})
		done <- err
	}()
	select {
	case <-waiting.waiting:
	case <-time.After(patience):
		f.t.Fatal("consumer did not wait")
	}
	return done
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(patience):
		t.Fatal("consumer did not return")
		return nil
	}
}

func TestAWaitingConsumerReceivesTheNextEffect(t *testing.T) {
	f := setup(t, rules.Ports{})
	done := f.consumer(context.Background())
	f.call(f.initialize)
	if err := ended(t, done); err != nil {
		t.Fatal(err)
	}
	f.nothing()
}

func TestASecondConsumerIsRefused(t *testing.T) {
	f := setup(t, rules.Ports{})
	ctx, cancel := context.WithCancel(context.Background())
	done := f.consumer(ctx)
	bounded, stop := context.WithTimeout(context.Background(), patience)
	defer stop()
	if _, err := f.service.Next(bounded, NextCommand{}); !errors.Is(err, ErrOccupied) {
		t.Fatalf("second consumer %v", err)
	}
	cancel()
	ended(t, done)
	// The place is free once the first consumer left.
	f.nothing()
}

func TestAConsumerThatGaveUpHasTakenNothing(t *testing.T) {
	f := setup(t, rules.Ports{})
	ctx, cancel := context.WithCancel(context.Background())
	done := f.consumer(ctx)
	cancel()
	if err := ended(t, done); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	f.call(f.initialize)
	for range 32 {
		if _, err := f.service.Next(ctx, NextCommand{}); !errors.Is(err, context.Canceled) {
			t.Fatalf("an ended consumer took: %v", err)
		}
	}
	f.take(rules.RecoverRetained)
}

func TestATakenEffectIsNeverHandedOutAgain(t *testing.T) {
	f := setup(t, rules.Ports{})
	p := f.call(f.initialize)
	effect := f.take(rules.RecoverRetained)
	// The consumer vanishes here; another one finds nothing.
	f.nothing()
	f.nothing()
	if !p.running() || f.status().Pending != 1 {
		t.Fatal("the effect is no longer outstanding")
	}
	if f.answer(effect.ID, rules.Restored{}) != rules.Applied {
		t.Fatal("late but outstanding answer refused")
	}
	p.succeeds()
}

func TestAnswersNobodyAwaitsAreRefused(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.call(f.initialize)
	refused := func(effect uint64, answer rules.Answer, want rules.Rejection) {
		t.Helper()
		before := f.status()
		if got := f.answer(effect, answer); got != want {
			t.Fatalf("rejection %d, want %d", got, want)
		}
		if f.status() != before {
			t.Fatal("a refused answer changed the updater")
		}
	}
	// The first effect has identity one and nobody has taken it yet.
	refused(1, rules.Restored{}, rules.NotOutstanding)
	effect := f.take(rules.RecoverRetained)
	if effect.ID != 1 {
		t.Fatalf("identity %d", effect.ID)
	}
	refused(2, rules.Restored{}, rules.NotOutstanding)
	refused(effect.ID, rules.Found{}, rules.Mismatched)
	refused(effect.ID, nil, rules.Mismatched)
	f.answer(effect.ID, rules.Restored{})
	refused(effect.ID, rules.Restored{}, rules.NotOutstanding)
}

func TestProgressBelongsToATakenDownload(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.offered()
	f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	report := func(effect uint64) rules.Rejection {
		t.Helper()
		result, err := f.service.Progress(context.Background(), ProgressCommand{
			Effect: effect, Progress: rules.Progress{Stage: rules.Transferring, ReceivedBytes: 1, TotalBytes: 2},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result.Rejection
	}
	// The download is the next identity and still queued.
	next := f.service.oldest()
	if report(next) != rules.NotOutstanding {
		t.Fatal("progress of an effect nobody took")
	}
	effect := f.take(rules.Transfer)
	if effect.ID != next || report(effect.ID) != rules.Applied {
		t.Fatal("progress refused")
	}
	if got := f.take(rules.Publish); got.ID != 0 || got.View.Progress.ReceivedBytes != 1 {
		t.Fatalf("published %+v", got)
	}
}

func TestTheConsumerEndsOnceTheUpdaterDrained(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.started(rules.Restored{})
	p := f.call(f.close)
	p.succeeds()
	f.take(rules.CancelPending)
	bounded, stop := context.WithTimeout(context.Background(), patience)
	defer stop()
	if _, err := f.service.Next(bounded, NextCommand{}); !errors.Is(err, ErrClosed) {
		t.Fatalf("after the drain: %v", err)
	}
}

func TestADrainWakesAWaitingConsumer(t *testing.T) {
	f := setup(t, every())
	f.started(rules.Restored{})
	f.call(func(ctx context.Context) error {
		_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{})
		return err
	})
	write := f.take(rules.WriteQuitPreference)
	closing := f.call(f.close)
	f.take(rules.CancelPending)
	bounded, stop := context.WithTimeout(context.Background(), patience)
	defer stop()
	done := f.consumer(bounded)
	f.answer(write.ID, confirmed(false, rules.OnNormalQuit))
	closing.succeeds()
	if err := ended(t, done); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}
