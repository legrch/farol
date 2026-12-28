package update

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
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

// An unasked download or install can wait for the desktop while the owner
// changes a choice. It is then withdrawn instead of handed out, and the next
// queued effect leaves.
func TestAChoiceChangedBeforeTheHandOutStopsAnUnaskedEffect(t *testing.T) {
	automatic := func(f *fixture) *pending {
		return f.call(func(ctx context.Context) error {
			_, err := f.service.SetAutomatic(ctx, SetAutomaticCommand{})
			return err
		})
	}
	onQuit := func(f *fixture) *pending {
		return f.call(func(ctx context.Context) error {
			_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{})
			return err
		})
	}
	for _, tc := range []struct {
		name     string
		choice   rules.Preference
		restored rules.Restored
		// reach brings the scheduled work to its queued effect.
		reach   func(*fixture)
		change  func(*fixture) *pending
		written rules.EffectKind
		scope   rules.Scope // the written choice's own
		view    string
	}{
		{"download", confirmed(true, ""), rules.Restored{}, func(f *fixture) {
			f.reply(rules.Publish, rules.Done{})
			f.reply(rules.Discover, found)
			f.reply(rules.Publish, rules.Done{})
			f.reply(rules.Publish, rules.Done{})
		}, automatic, rules.WriteAutomatic, "", "available"},
		// The automatic choice cannot be written while the view is applying.
		{"install", confirmed(true, rules.DownloadAndInstall), rules.Restored{Retained: true, Package: staged}, func(f *fixture) {
			f.reply(rules.Publish, rules.Done{})
		}, onQuit, rules.WriteQuitPreference, rules.OnNormalQuit, "ready"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t, rules.Ports{ReadAutomatic: true, WriteAutomatic: true, WriteOnQuit: true})
			p := f.call(f.initialize)
			f.reply(rules.ReadAutomatic, tc.choice)
			f.reply(rules.RecoverRetained, tc.restored)
			f.drain()
			p.succeeds()
			tick := f.call(func(ctx context.Context) error {
				_, err := f.service.ScheduledCheck(ctx, ScheduledCheckCommand{})
				return err
			})
			tc.reach(f)
			changed := tc.change(f)
			write := f.take(tc.written) // the transfer or apply before it is gone
			f.drain()
			tick.succeeds()
			if got := summary(f.status().View); !strings.HasPrefix(got, tc.view) {
				t.Fatalf("view %q", got)
			}
			if len(f.service.issued) != 1 {
				t.Fatalf("outstanding %v", f.service.issued)
			}
			f.answer(write.ID, confirmed(false, tc.scope))
			changed.succeeds()
		})
	}
}

// A caller's own command is its own consent.
func TestAChoiceChangedBeforeTheHandOutLeavesAnAskedEffect(t *testing.T) {
	f := setup(t, every())
	f.offered()
	f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	f.call(func(ctx context.Context) error {
		_, err := f.service.SetAutomatic(ctx, SetAutomaticCommand{})
		return err
	})
	f.take(rules.Transfer)
	f.take(rules.WriteAutomatic)
}

// A consumer that takes nothing holds one observation of the transfer, the
// newest, however many arrive, and no other effect moves.
func TestQueuedObservationsOfATransferStayOne(t *testing.T) {
	f := setup(t, rules.Ports{WriteOnQuit: true})
	f.offered()
	f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	transfer := f.take(rules.Transfer)
	report := func(received int64, stage rules.Stage) {
		t.Helper()
		f.clock.mu.Lock()
		f.clock.now += 1_000
		f.clock.mu.Unlock()
		progress := rules.Progress{Stage: stage}
		if stage == rules.Transferring {
			progress.ReceivedBytes, progress.TotalBytes = received, 100
		}
		result, err := f.service.Progress(context.Background(), ProgressCommand{Effect: transfer.ID, Progress: progress})
		if err != nil || result.Rejection != rules.Applied {
			t.Fatal(result, err)
		}
	}
	queued := func() []string {
		f.service.gate.Lock()
		defer f.service.gate.Unlock()
		out := []string{}
		for _, effect := range f.service.outbox {
			entry := string(effect.Kind)
			if effect.Kind == rules.Publish {
				entry += fmt.Sprintf(" %s %d", effect.View.Progress.Stage, effect.View.Progress.ReceivedBytes)
			}
			out = append(out, entry)
		}
		return out
	}
	holds := func(want ...string) {
		t.Helper()
		if got := queued(); !slices.Equal(got, want) {
			t.Fatalf("queued %q, want %q", got, want)
		}
	}
	report(10, rules.Transferring)
	write := f.call(func(ctx context.Context) error {
		_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{Enabled: true})
		return err
	})
	// The newer value takes the older one's place, before the write.
	for received := int64(11); received <= 100; received++ {
		report(received, rules.Transferring)
	}
	holds("publish transferring 100", "writeInstallOnQuitPreference")
	for range 100 {
		report(100, rules.Transferring)
	}
	holds("publish transferring 100", "writeInstallOnQuitPreference")
	report(0, rules.Verifying)
	holds("publish verifying 0", "writeInstallOnQuitPreference")
	closed := f.call(f.close)
	holds("publish verifying 0", "writeInstallOnQuitPreference", "cancelPending")
	f.take(rules.Publish)
	f.reply(rules.WriteQuitPreference, rules.Preference{Status: rules.Confirmed, Enabled: true, Scope: rules.OnNormalQuit})
	write.succeeds()
	if effect := f.take(rules.CancelPending); effect.ID != 0 {
		t.Fatalf("%+v", effect)
	}
	f.answer(transfer.ID, rules.Lost{})
	f.drain()
	closed.succeeds()
}

// Another publication ends the run: a later observation follows it instead of
// overtaking it, and one taken is not written again.
func TestAnObservationNeverOvertakesAnotherPublication(t *testing.T) {
	f := setup(t, rules.Ports{WriteOnQuit: true})
	f.offered()
	f.call(f.download)
	f.reply(rules.Publish, rules.Done{})
	transfer := f.take(rules.Transfer)
	received := int64(0)
	report := func() {
		t.Helper()
		f.clock.mu.Lock()
		f.clock.now += 1_000
		f.clock.mu.Unlock()
		received += 10
		if _, err := f.service.Progress(context.Background(), ProgressCommand{
			Effect: transfer.ID, Progress: rules.Progress{Stage: rules.Transferring, ReceivedBytes: received, TotalBytes: 100},
		}); err != nil {
			t.Fatal(err)
		}
	}
	report()
	f.call(func(ctx context.Context) error {
		_, err := f.service.SetOnQuit(ctx, SetOnQuitCommand{Enabled: true})
		return err
	})
	// The write ends and publishes what it left, after the queued observation.
	f.service.gate.Lock()
	write := f.service.outbox[1]
	f.service.gate.Unlock()
	if write.Kind != rules.WriteQuitPreference {
		t.Fatalf("%+v", write)
	}
	if got := f.take(rules.Publish); got.View.Progress.ReceivedBytes != 10 {
		t.Fatalf("%+v", got)
	}
	f.take(rules.WriteQuitPreference)
	report()
	f.answer(write.ID, rules.Lost{})
	report()
	report()
	var shown []int64
	for {
		effect, err := f.poll()
		if errors.Is(err, context.Canceled) {
			break
		}
		if err != nil || effect.Kind != rules.Publish {
			t.Fatal(effect.Kind, err)
		}
		shown = append(shown, effect.View.Progress.ReceivedBytes)
	}
	// Before the write's publication, its own, and the one that followed it.
	if !slices.Equal(shown, []int64{20, 20, 40}) {
		t.Fatal(shown)
	}
}

// What does not fit the effect leaves it outstanding, and what was never taken is
// asked about first.
func TestAnAnswerOfAnotherKindLeavesTheEffect(t *testing.T) {
	f := setup(t, rules.Ports{})
	p := f.call(f.initialize)
	send := func(effect uint64, kind rules.EffectKind, answer rules.Answer, want rules.Rejection) {
		t.Helper()
		result, err := f.service.Answer(t.Context(), AnswerCommand{Effect: effect, Kind: kind, Answer: answer})
		if err != nil || result.Rejection != want {
			t.Fatalf("%s %v: %+v %v, want %d", kind, answer, result, err, want)
		}
	}
	// Issued, and not taken yet.
	send(1, rules.Discover, nil, rules.NotOutstanding)
	effect := f.take(rules.RecoverRetained)
	send(effect.ID+1, rules.RecoverRetained, nil, rules.NotOutstanding)
	send(effect.ID, rules.Discover, rules.Lost{}, rules.Mismatched)
	send(effect.ID, rules.Discover, rules.Restored{}, rules.Mismatched)
	send(effect.ID, rules.RecoverRetained, nil, rules.Mismatched)
	if !p.running() {
		t.Fatal("a refused answer ended the command")
	}
	send(effect.ID, rules.RecoverRetained, rules.Restored{}, rules.Applied)
	send(effect.ID, rules.RecoverRetained, nil, rules.NotOutstanding)
	p.succeeds()
}

func TestTheConsumerWaitsForAnOpen(t *testing.T) {
	alive(t, func(t *testing.T, s *stand) {
		waiting, leave := context.WithTimeout(t.Context(), time.Second)
		defer leave()
		if _, err := s.Next(waiting, NextCommand{}); !errors.Is(err, ErrNotOpen) {
			t.Fatal(err)
		}
		taken := make(chan rules.Effect, 1)
		go func() { taken <- s.take(rules.RecoverRetained) }()
		synctest.Wait()
		if len(taken) != 0 {
			t.Fatal("something was handed out before an open")
		}
		s.open(t.Context(), rules.Ports{})
		s.answer(<-taken, rules.Restored{})
		// An open that is there is seen also by a consumer that has gone.
		if _, err := s.Next(gaveUp(t.Context()), NextCommand{}); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}
