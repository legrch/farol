package update

import (
	"context"
	"errors"
	"testing"
	"time"

	rules "github.com/legrch/farol/modules/release/domain/update"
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

func TestCloseReturnsOnlyAfterTheTimerOwner(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	release := make(chan struct{})
	f.timers.held = release
	f.described()
	f.reply(rules.DescribeNotice, rules.Notice{Key: "noticed"})
	f.reply(rules.Publish, rules.Done{})

	// A caller may still give up while the owner stops its timer.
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
