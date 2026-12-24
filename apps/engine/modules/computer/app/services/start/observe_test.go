package start

import (
	"context"
	"sync"
	"testing"
	"time"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func observe(t *testing.T, s *Service) *ObserveResult {
	t.Helper()
	result, err := s.Observe(context.Background(), ObserveCommand{})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func signal(t *testing.T, s *Service, event Signal) {
	t.Helper()
	if _, err := s.Signal(context.Background(), SignalCommand{Signal: event}); err != nil {
		t.Fatal(err)
	}
}

func samples(w *world) (count int) {
	for _, event := range w.calls() {
		if event == "sample" {
			count++
		}
	}
	return count
}

func repeated(verdict connector.Verdict, times int) []connector.Verdict {
	out := make([]connector.Verdict, times)
	for i := range out {
		out[i] = verdict
	}
	return out
}

func TestAHealthyTransportIsLeftAlone(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportHealthy, 1)
	if result := observe(t, s); result.Recorded || len(result.Reports) != 0 || samples(w) != 1 {
		t.Fatal(result, w.calls())
	}
}

func TestATransportNobodyCanTellIsRecordedOnce(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportUnknown, 2)
	if result := observe(t, s); !result.Recorded || w.runtime(t).State != connector.RuntimeUnknown {
		t.Fatal(result, w.calls())
	}
	if result := observe(t, s); result.Recorded || samples(w) != 1 {
		t.Fatal(result, w.calls())
	}
}

func TestALostTransportIsRecoveredOnce(t *testing.T) {
	for verdict, needed := range map[connector.Verdict]int{
		connector.TransportExited: 1, connector.TransportUnreachable: len(connector.SampleDelays),
	} {
		w, s, original := lost(t)
		w.verdicts = repeated(verdict, needed)
		result := observe(t, s)
		if len(result.Reports) != 1 || result.Reports[0].Code != codeRecovered ||
			result.Reports[0].Binding != original.Binding || samples(w) != needed {
			t.Fatal(verdict, result.Reports, w.calls())
		}
	}
}

func TestSleepAndTheOwnerExpireAnObservation(t *testing.T) {
	for _, event := range []Signal{Suspended, Suppressed, Closed} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		signal(t, s, event)
		if result := observe(t, s); len(result.Reports) != 0 || samples(w) != 0 {
			t.Fatal(event, result, w.calls())
		}
	}
	// An event during the sample ends what it saw before it acts.
	for _, event := range []Signal{Suspended, Invalidated} {
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportExited, 1)
		w.hooks["sample"] = func() { signal(t, s, event) }
		if result := observe(t, s); len(result.Reports) != 0 || w.called("begin-stop") {
			t.Fatal(event, result, w.calls())
		}
	}
}

// waited tells when a context is first asked for its end, which a wait does as
// it begins to wait.
type waited struct {
	context.Context
	once    *sync.Once
	waiting chan struct{}
}

func (c waited) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

// A recovery that fell asleep waits, and opens only once the host is awake.
func TestARecoveryWaitsOutASleep(t *testing.T) {
	w, s, original := lost(t)
	s.mu.lock()
	epoch := s.supervision.Epoch()
	s.mu.unlock()
	w.hooks["close-session"] = func() { signal(t, s, Suspended) }
	waiting, answered := make(chan struct{}), make(chan *RecoverResult)
	resumed := s.resumed(epoch)
	go func() {
		answered <- recovery(t, s, RecoverCommand{Original: original,
			Observed: func() bool { return s.standing(epoch) },
			Resumed: func(ctx context.Context) func() bool {
				return resumed(waited{ctx, &sync.Once{}, waiting})
			}})
	}()
	select {
	case <-waiting:
	case result := <-answered:
		t.Fatal("did not wait", result.Code, w.calls())
	}
	if w.called("open") {
		t.Fatal("opened on a sleeping host", w.calls())
	}
	signal(t, s, Resumed)
	if result := <-answered; result.Status != Done {
		t.Fatal(result.Status, result.Code, w.calls())
	}
}

func TestAnObservationHandsItsRecoveryTheWayThroughASleep(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportExited, 1)
	woken := make(chan struct{})
	w.hooks["close-session"] = func() {
		signal(t, s, Suspended)
		go func() {
			defer close(woken)
			signal(t, s, Resumed)
		}()
	}
	result := observe(t, s)
	<-woken
	if len(result.Reports) != 1 || result.Reports[0].Code != codeRecovered {
		t.Fatal(result.Reports, w.calls())
	}
}

func TestAnObservationBesideAnotherJoinsIt(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportHealthy, 2)
	sampling, release := make(chan struct{}), make(chan struct{})
	var once bool
	w.hooks["sample"] = func() {
		if !once {
			once = true
			close(sampling)
			<-release
		}
	}
	first := make(chan struct{})
	go func() {
		defer close(first)
		observe(t, s)
	}()
	<-sampling
	// The invalidated check owes one fresh look.
	signal(t, s, Invalidated)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		observe(t, s)
	}()
	for {
		s.mu.lock()
		owed := s.again
		s.mu.unlock()
		if owed {
			break
		}
	}
	close(release)
	<-first
	<-joined
	if samples(w) != 2 {
		t.Fatal(w.calls())
	}
}

// The record of an unknown transport is an attempt of its own: whatever arrives
// while it takes the reservation or the slot ends it, and spends nothing.
func TestAnObservationThatExpiresBeforeItsRecordWritesNothing(t *testing.T) {
	for _, hook := range []string{"hold", "claim"} {
		for _, event := range []Signal{Suspended, Invalidated, Suppressed, Closed} {
			w, s, _ := lost(t)
			w.verdicts = repeated(connector.TransportUnknown, 2)
			w.hooks[hook] = func() { signal(t, s, event) }
			if result := observe(t, s); result.Recorded || w.called("runtime:outcome_unknown") {
				t.Fatal(hook, event, w.calls())
			}
			if event == Closed {
				continue
			}
			delete(w.hooks, hook)
			signal(t, s, Resumed)
			if result := observe(t, s); !result.Recorded {
				t.Fatal(hook, event, "spent without a record", w.calls())
			}
		}
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportUnknown, 2)
		var settled <-chan struct{}
		w.hooks[hook] = func() {
			result, _ := s.Withdraw(context.Background(), WithdrawCommand{})
			settled = result.Settled
			select {
			case <-settled:
				t.Error(hook, "settled while the record is under way")
			default:
			}
		}
		if result := observe(t, s); result.Recorded || w.called("runtime:outcome_unknown") {
			t.Fatal(hook, "withdrawn", w.calls())
		}
		<-settled
		delete(w.hooks, hook)
		if result := observe(t, s); !result.Recorded {
			t.Fatal(hook, "spent without a record", w.calls())
		}
	}
}

// A suppression may spend between the look of a later observation and its
// action: the runtime is still acted on once.
func TestASuppressedRuntimeIsNotActedOnByALaterObservation(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportExited, 1)
	reached, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	first := true
	// The suppression stands in its own capture while the observation looks.
	w.hooks["held"] = func() {
		if first {
			first = false
			close(reached)
			<-release
		}
	}
	go func() {
		defer close(done)
		signal(t, s, Suppressed)
	}()
	<-reached
	w.hooks["sample"] = func() {
		close(release)
		<-done
	}
	if result := observe(t, s); len(result.Reports) != 0 || w.called("begin-stop") {
		t.Fatal(result.Reports, w.calls())
	}
}

// A sleeping host is not observed, not even by waiting for a look that began
// before the sleep.
func TestAnObservationDuringASleepReturnsAtOnce(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportHealthy, 1)
	sampling, release := make(chan struct{}), make(chan struct{})
	w.hooks["sample"] = func() {
		close(sampling)
		<-release
	}
	first, asleep := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(first)
		observe(t, s)
	}()
	<-sampling
	signal(t, s, Suspended)
	go func() {
		defer close(asleep)
		observe(t, s)
	}()
	select {
	case <-asleep:
	case <-time.After(5 * time.Second):
		t.Error("waited during a sleep")
	}
	close(release)
	<-first
	<-asleep
}

// Every sample taken is told, for the log to keep the changes; one never taken
// or expired is not.
func TestEachSampleOfHealthIsTold(t *testing.T) {
	for verdict, state := range map[connector.Verdict]string{
		connector.TransportHealthy: "healthy", connector.TransportExited: "failed",
		connector.TransportUnknown: "failed",
	} {
		w, s, original := lost(t)
		w.verdicts = repeated(verdict, 1)
		observe(t, s)
		if len(w.rows) == 0 || w.rows[0] != original.RuntimeGeneration+" "+state {
			t.Fatal(verdict, w.rows)
		}
	}
	w, s, original := lost(t)
	w.verdicts = []connector.Verdict{connector.TransportUnreachable, connector.TransportHealthy}
	observe(t, s)
	w.wrote(t, original.RuntimeGeneration+" failed", original.RuntimeGeneration+" healthy")

	w, s, _ = lost(t)
	w.verdicts = repeated(connector.TransportExited, 1)
	w.hooks["sample"] = func() { signal(t, s, Invalidated) }
	observe(t, s)
	w.wrote(t)
}
