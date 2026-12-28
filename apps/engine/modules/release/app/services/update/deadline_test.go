package update

import (
	"context"
	"errors"
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

func (f *fixture) stopped(t *timer) {
	f.t.Helper()
	select {
	case <-t.stopped:
	case <-time.After(patience):
		f.t.Fatal("timer not stopped")
	}
}

// expire fires a bound and waits until its owner has dealt with it.
func (f *fixture) expire(t *timer) {
	f.t.Helper()
	t.fired <- time.Time{}
	f.stopped(t)
}

func (f *fixture) idle() {
	f.t.Helper()
	deadline := time.Now().Add(patience)
	for {
		f.gate.Lock()
		running := f.service.watching
		f.gate.Unlock()
		if running == nil {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatal("the timer owner still runs")
		}
		time.Sleep(time.Millisecond)
	}
}

// described brings a lifetime to a queued notice effect of its first offer.
func (f *fixture) described() *pending {
	f.t.Helper()
	p := f.call(f.check)
	f.reply(rules.Publish, rules.Done{})
	f.reply(rules.Discover, found)
	return p
}

func TestANoticeIsBoundedFromTheHandOut(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	p := f.described()
	if len(f.timers.all()) != 0 {
		t.Fatal("bounded before anybody took it")
	}
	effect := f.take(rules.DescribeNotice)
	made := f.timers.all()
	if len(made) != 1 || made[0].after != 5*time.Second {
		t.Fatalf("bounds %v", made)
	}
	f.expire(made[0])
	f.idle()
	if got := f.status().View.Notice.BlockedBy; got != "UPDATE_NOTICE_OUTCOME_UNKNOWN" {
		t.Fatalf("blocked %q", got)
	}
	if f.answer(effect.ID, rules.Notice{Key: "late"}) != rules.NotOutstanding {
		t.Fatal("a late answer was accepted")
	}
	f.reply(rules.Publish, rules.Done{})
	p.succeeds()
	if err := f.call(f.close).result(); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("close %v", err)
	}
}

func TestAnAnswerStopsTheBound(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	f.described()
	f.reply(rules.DescribeNotice, rules.Notice{Key: "noticed"})
	f.stopped(f.timers.all()[0])
	f.idle()
}

func TestOtherEffectsHaveNoBound(t *testing.T) {
	f := setup(t, every())
	f.started(rules.Restored{})
	if len(f.timers.all()) != 0 {
		t.Fatal("reads are bounded")
	}
}

// The service has no other way to expire an effect.
func TestOnlyTheBoundExpires(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	f.described()
	effect := f.take(rules.DescribeNotice)
	if f.answer(effect.ID, rules.Expired{}) != rules.Mismatched {
		t.Fatal("the desktop expired an effect")
	}
}

func TestTwoBoundsRunSideBySide(t *testing.T) {
	for _, first := range []int{0, 1} {
		f := setup(t, every())
		f.offered()
		before := len(f.timers.all())
		p := f.acknowledge("noticed")
		seen := f.take(rules.MarkSeen)
		f.call(f.check)
		f.reply(rules.Publish, rules.Done{})
		f.reply(rules.Discover, found)
		resolve := f.take(rules.ResolveFailure)
		made := f.timers.all()[before:]
		if len(made) != 2 {
			t.Fatalf("bounds %d", len(made))
		}
		f.expire(made[first])
		gone, left := seen, resolve
		if first == 1 {
			gone, left = resolve, seen
		}
		if f.answer(gone.ID, rules.Done{}) != rules.NotOutstanding || f.answer(left.ID, rules.Done{}) != rules.Applied {
			t.Fatalf("bound %d expired the other effect", first)
		}
		f.stopped(made[1-first])
		if first == 0 {
			p.succeeds()
		}
	}
}

// The timer port is called without the gate, so the answer can win.
func TestAnEffectAnsweredBeforeItsBoundStartsNoOwner(t *testing.T) {
	f := setup(t, rules.Ports{Notice: true})
	f.started(rules.Restored{})
	f.described()
	f.timers.created = func() {
		f.service.Answer(context.Background(), AnswerCommand{Effect: f.service.oldest(), Kind: rules.DescribeNotice, Answer: rules.Notice{Key: "noticed"}})
	}
	f.take(rules.DescribeNotice)
	select {
	case <-f.timers.all()[0].stopped:
	default:
		t.Fatal("timer left running")
	}
	if f.service.watching != nil {
		t.Fatal("an owner started for a settled effect")
	}
}
