package update

import (
	"context"
	"errors"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

// invariants runs at the end of every critical section, so it sees every state
// the service ever lets another goroutine see.
func (f *fixture) invariants() {
	s := f.service
	lane, write, seen := 0, 0, 0
	for _, held := range s.issued {
		switch held.kind {
		case rules.WriteAutomatic, rules.WriteQuitPreference:
			write++
		case rules.MarkSeen:
			seen++
		default:
			lane++
		}
	}
	if lane > 1 || write > 1 || seen > 1 {
		f.t.Errorf("outstanding at once: %d in the lane, %d writes, %d acknowledgements", lane, write, seen)
	}
	last := uint64(0)
	for _, effect := range s.outbox {
		if effect.ID == 0 {
			continue
		}
		if held, ok := s.issued[effect.ID]; !ok || held.taken || effect.ID <= last {
			f.t.Errorf("queued effect %d after %d: outstanding %v, taken %v", effect.ID, last, ok, held.taken)
		}
		last = effect.ID
	}
	for call, joined := range s.waiters {
		if len(joined) == 0 {
			f.t.Errorf("call %d is waited for by nobody", call)
		}
		for waiter := range joined {
			if len(waiter) != 0 {
				f.t.Error("a completed command still waits")
			}
		}
	}
}

func pick[T any](random *rand.Rand, from ...T) T { return from[random.IntN(len(from))] }

// plausible is an answer the effect can give, mostly a successful one.
func plausible(random *rand.Rand, effect rules.Effect) rules.Answer {
	if random.IntN(12) == 0 {
		return rules.Lost{}
	}
	refused := rules.Refused{Code: pick(random, "UPDATE_NETWORK_FAILURE", "UPDATE_STAGING_OUTCOME_UNKNOWN"), Recovery: rules.NotRequired}
	handoff := pick(random,
		rules.Handoff{Status: rules.Accepted},
		rules.Handoff{Status: rules.Blocked, Code: "UPDATE_WORK_PENDING"},
		rules.Handoff{Status: rules.Unknown, Code: "UPDATE_HANDOFF_UNKNOWN"})
	switch effect.Kind {
	case rules.RecoverRetained:
		return pick[rules.Answer](random, rules.Restored{}, rules.Restored{Retained: true, Package: staged},
			rules.Restored{RollbackVersion: "1.0.0"}, rules.Restored{RecoveryVersion: "1.0.0"})
	case rules.Discover:
		return pick[rules.Answer](random, found, found, rules.Found{}, refused)
	case rules.Transfer, rules.Import:
		return pick[rules.Answer](random, rules.Staged{Package: staged}, rules.Staged{Package: staged}, refused)
	case rules.Apply, rules.ApplyQuitting, rules.RestorePrevious:
		return handoff
	case rules.DescribeNotice:
		return rules.Notice{Key: "noticed"}
	case rules.ReadAutomatic:
		return confirmed(random.IntN(2) == 0, pick(random, "", rules.DownloadAndInstall))
	case rules.ReadQuitPreference:
		return confirmed(random.IntN(2) == 0, rules.OnNormalQuit)
	case rules.WriteAutomatic:
		return confirmed(effect.Enabled, effect.Scope)
	case rules.WriteQuitPreference:
		return confirmed(effect.Enabled, rules.OnNormalQuit)
	case rules.Retain, rules.SkipBuild, rules.DeferBuild:
		return pick[rules.Answer](random, rules.Done{}, rules.Done{}, rules.Done{}, refused)
	default:
		return rules.Done{}
	}
}

// coverage counts what the seeds reached. Which rare effects a run reaches
// depends on scheduling, so only the ones every run reaches by far are required,
// so that the test cannot pass by doing nothing; the rest is logged.
type coverage struct {
	taken        [32]atomic.Int64
	lost, closed atomic.Int64
}

var counted = []rules.EffectKind{
	rules.Publish, rules.RecoverRetained, rules.Discover, rules.Transfer, rules.Import, rules.Retain, rules.SkipBuild,
	rules.DeferBuild, rules.Apply, rules.ApplyQuitting, rules.RestorePrevious, rules.DescribeNotice, rules.MarkSeen,
	rules.ResolveFailure, rules.ReadAutomatic, rules.WriteAutomatic, rules.ReadQuitPreference, rules.WriteQuitPreference,
	rules.CancelPending,
}

// desktop is the single consumer: it answers late, twice, wrongly and out of
// order, and reports progress. It returns the error that ended it.
func (f *fixture) desktop(random *rand.Rand, taken *atomic.Int64, seen *coverage) error {
	var held []rules.Effect
	var last uint64
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	receive := func(effect rules.Effect) {
		taken.Add(1)
		seen.taken[slices.Index(counted, effect.Kind)].Add(1)
		if effect.ID == 0 {
			return
		}
		if effect.ID <= last {
			f.t.Errorf("effect %d handed out after %d", effect.ID, last)
		}
		last = effect.ID
		held = append(held, effect)
	}
	for {
		if len(held) > 0 && random.IntN(3) > 0 {
			index := random.IntN(len(held))
			effect := held[index]
			held = append(held[:index], held[index+1:]...)
			if made := f.timers.all(); len(made) > 0 && bounded(effect.Kind) && random.IntN(8) == 0 {
				select {
				case pick(random, made...).fired <- time.Time{}:
				default:
				}
			}
			if effect.Kind == rules.Transfer {
				f.service.Progress(ctx, ProgressCommand{Effect: effect.ID, Progress: rules.Progress{
					Stage: rules.Transferring, ReceivedBytes: random.Int64N(10), TotalBytes: 10,
				}})
			}
			if random.IntN(10) == 0 {
				f.service.Answer(ctx, AnswerCommand{Effect: effect.ID, Answer: rules.Expired{}})
			}
			answer := plausible(random, effect)
			f.service.Answer(ctx, AnswerCommand{Effect: effect.ID, Answer: answer})
			result, _ := f.service.Answer(ctx, AnswerCommand{Effect: effect.ID, Answer: answer})
			if result.Rejection != rules.NotOutstanding {
				f.t.Errorf("second answer of %s: %d", effect.Kind, result.Rejection)
			}
			continue
		}
		var next *NextResult
		var err error
		if len(held) > 0 {
			next, err = f.service.Next(ask(context.Canceled), NextCommand{})
			if errors.Is(err, context.Canceled) || errors.Is(err, ErrClosed) {
				runtime.Gosched()
				continue
			}
		} else {
			next, err = f.service.Next(ctx, NextCommand{})
		}
		if err != nil {
			return err
		}
		receive(next.Effect)
	}
}

// command issues one random command, sometimes by a caller that gives up.
func (f *fixture) command(random *rand.Rand) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	if random.IntN(5) == 0 {
		yields := random.IntN(4)
		go func() {
			for range yields {
				runtime.Gosched()
			}
			cancel()
		}()
	}
	s := f.service
	var err error
	switch random.IntN(16) {
	case 0:
		_, err = s.Initialize(ctx, InitializeCommand{})
	case 1:
		_, err = s.Check(ctx, CheckCommand{Manual: random.IntN(2) == 0})
	case 2:
		_, err = s.ManualCheck(ctx, ManualCheckCommand{})
	case 3:
		_, err = s.ScheduledCheck(ctx, ScheduledCheckCommand{})
	case 4:
		_, err = s.Download(ctx, DownloadCommand{})
	case 5:
		_, err = s.Skip(ctx, SkipCommand{})
	case 6:
		_, err = s.Later(ctx, LaterCommand{})
	case 7:
		_, err = s.Restart(ctx, RestartCommand{})
	case 8:
		_, err = s.ConfirmRestart(ctx, ConfirmRestartCommand{Version: "2.0.0"})
	case 9:
		_, err = s.Restore(ctx, RestoreCommand{Action: pick(random, rules.Recover, rules.Rollback)})
	case 10:
		_, err = s.PrepareLocal(ctx, PrepareLocalCommand{})
	case 11:
		_, err = s.Acknowledge(ctx, AcknowledgeCommand{Key: "noticed"})
	case 12:
		_, err = s.SetAutomatic(ctx, SetAutomaticCommand{Enabled: random.IntN(2) == 0, Scope: pick(random, "", rules.DownloadAndInstall)})
	case 13:
		_, err = s.SetOnQuit(ctx, SetOnQuitCommand{Enabled: random.IntN(2) == 0})
	case 14:
		if random.IntN(4) == 0 {
			_, err = s.ApplyOnQuit(ctx, ApplyOnQuitCommand{
				Request: rules.QuitRequest{Kind: rules.OrdinaryQuit, DeadlineAt: 1 << 40}, Eligibility: rules.Eligible,
			})
		}
	default:
		_, err = s.Status(ctx, StatusQuery{})
	}
	// A command ends completed (failed by a lost last publication included), or
	// its caller gave up, or the channel is lost.
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrUnavailable) && !errors.Is(err, ErrFailed) {
		f.t.Errorf("command: %v", err)
	}
}

func interleave(t *testing.T, seed uint64, total *coverage) {
	f := setup(t, every())
	f.gate.before = f.invariants
	var taken atomic.Int64
	consumer := make(chan error, 1)
	go func() { consumer <- f.desktop(rand.New(rand.NewPCG(seed, 1)), &taken, total) }()
	initialized := make(chan struct{})
	go func() {
		defer close(initialized)
		if seed%8 != 0 { // some lifetimes race Initialize as well
			if err := f.initialize(context.Background()); err != nil && !errors.Is(err, ErrUnavailable) {
				t.Errorf("initialize: %v", err)
			}
		}
	}()
	// ending holds Lose and Close, which wait for the commanders' progress.
	var workers, ending sync.WaitGroup
	for worker := range uint64(4) {
		workers.Go(func() {
			random := rand.New(rand.NewPCG(seed, 2+worker))
			if worker%2 == 0 {
				<-initialized
			}
			for range 24 {
				f.command(random)
			}
		})
	}
	random := rand.New(rand.NewPCG(seed, 10))
	lose, closeAt := seed%2 == 0, int64(random.IntN(60))
	loseAt := int64(random.IntN(60))
	finished := make(chan struct{})
	go func() { workers.Wait(); close(finished) }()
	reached := func(count int64) {
		for taken.Load() < count {
			select {
			case <-finished:
				return
			default:
				runtime.Gosched()
			}
		}
	}
	if lose {
		ending.Go(func() {
			reached(loseAt)
			f.service.Lose(context.Background(), LoseCommand{})
		})
	}
	closes := make([]error, 2)
	for index := range closes {
		ending.Go(func() {
			reached(closeAt)
			ctx, cancel := context.WithTimeout(context.Background(), patience)
			defer cancel()
			_, closes[index] = f.service.Close(ctx, CloseCommand{})
		})
	}
	done := make(chan struct{})
	go func() { <-finished; ending.Wait(); <-initialized; close(done) }()
	select {
	case <-done:
	case <-time.After(2 * patience):
		t.Fatalf("seed %d: commands did not complete", seed)
	}
	if closes[0] != closes[1] || closes[0] != nil && !errors.Is(closes[0], ErrUnconfirmed) {
		t.Fatalf("seed %d: closers %v", seed, closes)
	}
	select {
	case err := <-consumer:
		switch {
		case errors.Is(err, ErrClosed):
			total.closed.Add(1)
		case errors.Is(err, ErrUnavailable):
			total.lost.Add(1)
		default:
			t.Fatalf("seed %d: consumer %v", seed, err)
		}
	case <-time.After(2 * patience):
		t.Fatalf("seed %d: the consumer did not end", seed)
	}
	f.gate.Lock()
	defer f.gate.Unlock()
	s := f.service
	if len(s.issued) != 0 || len(s.waiters) != 0 || s.watching != nil {
		t.Fatalf("seed %d: left %d effects, %d callers, owner %v", seed, len(s.issued), len(s.waiters), s.watching != nil)
	}
}

func TestConcurrentCommandsAnswersCloseAndLose(t *testing.T) {
	before := runtime.NumGoroutine()
	var reached coverage
	for seed := range uint64(300) {
		interleave(t, seed, &reached)
		if t.Failed() {
			t.Fatalf("seed %d", seed)
		}
	}
	for index, kind := range counted {
		t.Logf("%s taken %d times", kind, reached.taken[index].Load())
	}
	for _, kind := range []rules.EffectKind{
		rules.Publish, rules.RecoverRetained, rules.Discover, rules.DescribeNotice, rules.WriteAutomatic,
		rules.WriteQuitPreference, rules.CancelPending,
	} {
		if reached.taken[slices.Index(counted, kind)].Load() == 0 {
			t.Errorf("no seed reached %s", kind)
		}
	}
	t.Logf("closed %d, lost %d", reached.closed.Load(), reached.lost.Load())
	if reached.closed.Load() == 0 || reached.lost.Load() == 0 {
		t.Error("one ending was never reached")
	}
	deadline := time.Now().Add(patience)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			t.Fatalf("goroutines left: %d, started with %d", runtime.NumGoroutine(), before)
		}
		time.Sleep(time.Millisecond)
	}
}
