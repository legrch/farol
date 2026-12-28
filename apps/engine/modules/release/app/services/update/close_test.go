package update

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func TestCloseWaitsForAPreferenceWrite(t *testing.T) {
	f := setup(t, every())
	f.started(rules.Restored{})
	f.call(func(ctx context.Context) error {
		_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{})
		return err
	})
	write := f.take(rules.WriteQuitPreference)
	p := f.call(f.close)
	f.take(rules.CancelPending)
	if !p.running() {
		t.Fatal("closed over an outstanding write")
	}
	f.answer(write.ID, confirmed(false, rules.OnNormalQuit))
	p.succeeds()
}

func TestCloseWaitsForANoticeWrite(t *testing.T) {
	f := setup(t, every())
	f.offered()
	f.acknowledge("noticed")
	seen := f.take(rules.MarkSeen)
	p := f.call(f.close)
	if !p.running() {
		t.Fatal("closed over an outstanding notice write")
	}
	f.answer(seen.ID, rules.Done{})
	p.succeeds()
}

func TestCloseWaitsForTheIssuedOperation(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.offered()
	download := f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	transfer := f.take(rules.Transfer)
	p := f.call(f.close)
	f.take(rules.CancelPending)
	f.answer(transfer.ID, rules.Staged{Package: staged})
	if !p.running() {
		t.Fatal("closed before retention")
	}
	f.reply(rules.Retain, rules.Done{})
	p.succeeds()
	download.succeeds()
}

func TestEveryCloserGetsTheSameAnswer(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	f.described()
	f.take(rules.DescribeNotice)
	var closers []*pending
	for range 4 {
		closers = append(closers, f.call(f.close))
	}
	f.take(rules.CancelPending)
	f.nothing() // cancelled once
	f.expire(f.timers.all()[0])
	for _, p := range closers {
		if err := p.result(); !errors.Is(err, ErrUnconfirmed) {
			t.Fatalf("closer %v", err)
		}
	}
	if err := f.call(f.close).result(); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("later closer %v", err)
	}
}

func TestACloserThatGaveUpStillCloses(t *testing.T) {
	f := setup(t, rules.Ports{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.call(f.initialize)
	if err := f.close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("close %v", err)
	}
	f.take(rules.RecoverRetained)
	f.take(rules.CancelPending)
}

// The owner is held where it reads the clock to expire an effect that the
// desktop answers meanwhile, so the updater drains while the owner still runs.
func TestCloseReturnsOnlyAfterTheTimerOwner(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	described := f.described()
	effect := f.take(rules.DescribeNotice)
	expiring, release := make(chan struct{}), make(chan struct{})
	var held atomic.Bool
	f.clock.called = func() {
		if held.CompareAndSwap(false, true) {
			close(expiring)
			<-release
		}
	}
	f.timers.all()[0].fired <- time.Time{}
	<-expiring
	f.answer(effect.ID, rules.Notice{Key: "noticed"})
	f.reply(rules.Publish, rules.Done{})
	described.succeeds()

	// A caller may still give up while the owner has not returned.
	bounded, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	if err := f.close(bounded); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("close %v", err)
	}
	p := f.call(f.close)
	select {
	case <-p.done:
		t.Fatal("returned while the owner runs")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	p.succeeds()
}

// gaveUp joins a running command and gives up, many times over, and fails if any
// of it stayed behind.
func (f *fixture) gaveUp(join func() *pending) {
	f.t.Helper()
	before, waiting := f.service.state, f.status().Pending
	for range 100 {
		p := join()
		p.cancel()
		if err := p.result(); !errors.Is(err, context.Canceled) {
			f.t.Fatalf("joiner %v", err)
		}
	}
	if !reflect.DeepEqual(f.service.state, before) {
		f.t.Fatal("the state grew with callers that gave up")
	}
	if got := f.status().Pending; got != waiting {
		f.t.Fatalf("%d callers wait, %d did", got, waiting)
	}
}

func TestCallersThatGaveUpOnACloseLeaveNothingBehind(t *testing.T) {
	f := setup(t, rules.Ports{})
	f.offered()
	download := f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	transfer := f.take(rules.Transfer)
	first := f.call(f.close)
	f.gaveUp(func() *pending { return f.call(f.close) })
	later := f.call(f.close)
	f.take(rules.CancelPending)
	f.answer(transfer.ID, rules.Staged{Package: staged})
	f.reply(rules.Retain, rules.Done{})
	for _, p := range []*pending{first, later, download} {
		p.succeeds()
	}
	f.call(f.close).succeeds()
}

func TestShutdownBeforeAnOpenIsCleanAndFinal(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		if _, err := s.Shutdown(t.Context(), ShutdownCommand{}); err != nil {
			t.Fatal(err)
		}
		if refused := <-s.open(t.Context(), rules.Ports{}); !errors.Is(refused.err, ErrUnavailable) {
			t.Error(refused)
		}
	})
}

// A desktop that is gone is not waited for: the initialize it did not serve ends
// with the channel.
func TestShutdownDuringAnOpenEndsIt(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		open := s.open(t.Context(), rules.Ports{})
		began := time.Now()
		if _, err := s.Shutdown(t.Context(), ShutdownCommand{}); err != nil || time.Since(began) != 0 {
			t.Fatal(err, time.Since(began))
		}
		synctest.Wait()
		if len(open) != 1 {
			t.Error("open still waits")
		}
	})
}

// A write that was handed out may still land, so no shutdown calls that clean.
func TestShutdownWithAWriteOutIsUnconfirmed(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		service := s.opened(rules.Ports{WriteOnQuit: true})
		go func() { _, _ = service.SetOnQuit(context.Background(), SetOnQuitCommand{Enabled: true}) }()
		s.take(rules.WriteQuitPreference)
		for range 2 {
			if _, err := s.Shutdown(t.Context(), ShutdownCommand{}); err != ErrUnconfirmed {
				t.Error("reported", err)
			}
		}
	})
}

// A close that never drains ends the shutdown at its bound.
func TestShutdownDoesNotWaitForever(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		service := s.opened(rules.Ports{})
		watching := make(chan struct{})
		service.gate.Lock()
		service.watching = watching
		service.gate.Unlock()
		began := time.Now()
		_, err := s.Shutdown(t.Context(), ShutdownCommand{})
		if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || time.Since(began) != closeBound {
			t.Error(err, time.Since(began))
		}
		close(watching)
	})
}
