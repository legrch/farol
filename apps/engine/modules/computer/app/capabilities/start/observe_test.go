package start

import (
	"context"
	"sync"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func observe(t *testing.T, s *Capability) []connection.Report {
	t.Helper()
	return s.Observe(context.Background())
}

// unknowns counts the records of an unknown transport.
func unknowns(w *world) (count int) {
	for _, event := range w.calls() {
		if event == "runtime:outcome_unknown" {
			count++
		}
	}
	return count
}

func signal(t *testing.T, s *Capability, event capabilityport.ConnectionEvent) {
	t.Helper()
	s.Signal(context.Background(), event)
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
	if reports := observe(t, s); unknowns(w) != 0 || len(reports) != 0 || samples(w) != 1 {
		t.Fatal(reports, w.calls())
	}
}

func TestATransportNobodyCanTellIsRecordedOnce(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportUnknown, 2)
	if observe(t, s); unknowns(w) != 1 || w.runtime(t).State != connector.RuntimeUnknown {
		t.Fatal(w.calls())
	}
	if observe(t, s); unknowns(w) != 1 || samples(w) != 1 {
		t.Fatal(w.calls())
	}
}

func TestALostTransportIsRecoveredOnce(t *testing.T) {
	for verdict, needed := range map[connector.Verdict]int{
		connector.TransportExited:      1,
		connector.TransportUnreachable: len(connector.SampleDelays),
	} {
		w, s, original := lost(t)
		w.verdicts = repeated(verdict, needed)
		reports := observe(t, s)
		if len(reports) != 1 || reports[0].Code != codeRecovered ||
			reports[0].Binding != original.Binding || samples(w) != needed {
			t.Fatal(verdict, reports, w.calls())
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
	s.mu.Lock()
	epoch := s.supervision.Epoch()
	s.mu.Unlock()
	w.hooks["close-session"] = func() { signal(t, s, capabilityport.ConnectionSuspended) }
	waiting, answered := make(chan struct{}), make(chan recovered)
	sleeper := s.resumed(epoch)
	go func() {
		answered <- recoverOnce(t, s, func() bool { return s.standing(epoch) }, func(ctx context.Context) func() bool {
			return sleeper(waited{ctx, &sync.Once{}, waiting})
		}, original)
	}()
	select {
	case <-waiting:
	case result := <-answered:
		t.Fatal("did not wait", result.Code, w.calls())
	}
	if w.called("open") {
		t.Fatal("opened on a sleeping host", w.calls())
	}
	signal(t, s, capabilityport.ConnectionResumed)
	if result := <-answered; result.Status != connector.RecordDone {
		t.Fatal(result.Status, result.Code, w.calls())
	}
}

func TestAnObservationHandsItsRecoveryTheWayThroughASleep(t *testing.T) {
	w, s, _ := lost(t)
	w.verdicts = repeated(connector.TransportExited, 1)
	woken := make(chan struct{})
	w.hooks["close-session"] = func() {
		signal(t, s, capabilityport.ConnectionSuspended)
		go func() {
			defer close(woken)
			signal(t, s, capabilityport.ConnectionResumed)
		}()
	}
	reports := observe(t, s)
	<-woken
	if len(reports) != 1 || reports[0].Code != codeRecovered {
		t.Fatal(reports, w.calls())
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
	signal(t, s, capabilityport.ConnectionChanging)
	joined := make(chan struct{})
	go func() {
		defer close(joined)
		observe(t, s)
	}()
	for {
		s.mu.Lock()
		owed := s.again
		s.mu.Unlock()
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
		for _, event := range []capabilityport.ConnectionEvent{capabilityport.ConnectionSuspended, capabilityport.ConnectionChanging, capabilityport.ConnectionStopping, capabilityport.ConnectionClosed} {
			w, s, _ := lost(t)
			w.verdicts = repeated(connector.TransportUnknown, 2)
			w.hooks[hook] = func() { signal(t, s, event) }
			if observe(t, s); w.called("runtime:outcome_unknown") {
				t.Fatal(hook, event, w.calls())
			}
			if event == capabilityport.ConnectionClosed {
				continue
			}
			delete(w.hooks, hook)
			signal(t, s, capabilityport.ConnectionResumed)
			if observe(t, s); unknowns(w) != 1 {
				t.Fatal(hook, event, "spent without a record", w.calls())
			}
		}
		w, s, _ := lost(t)
		w.verdicts = repeated(connector.TransportUnknown, 2)
		var settled <-chan struct{}
		w.hooks[hook] = func() {
			settled = s.withdraw()
			select {
			case <-settled:
				t.Error(hook, "settled while the record is under way")
			default:
			}
		}
		if observe(t, s); w.called("runtime:outcome_unknown") {
			t.Fatal(hook, "withdrawn", w.calls())
		}
		<-settled
		delete(w.hooks, hook)
		if observe(t, s); unknowns(w) != 1 {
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
		signal(t, s, capabilityport.ConnectionStopping)
	}()
	<-reached
	w.hooks["sample"] = func() {
		close(release)
		<-done
	}
	if reports := observe(t, s); len(reports) != 0 || w.called("begin-stop") {
		t.Fatal(reports, w.calls())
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
	signal(t, s, capabilityport.ConnectionSuspended)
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

const (
	failedHealth = "Setup connection.health failed CONNECTION_HEALTH_FAILED"
	healthyAgain = "Setup connection.health done "
)

// Every sample taken is told, for the log to keep the changes; one never taken
// or expired is not.
func TestEachSampleOfHealthIsTold(t *testing.T) {
	for verdict, state := range map[connector.Verdict]string{
		connector.TransportHealthy: "healthy",
		connector.TransportExited:  "failed",
		connector.TransportUnknown: "failed",
	} {
		w, s, original := lost(t)
		w.verdicts = repeated(verdict, 1)
		observe(t, s)
		if s.last.runtime != original.RuntimeGeneration || state == "failed" && (len(w.rows) == 0 || w.rows[0] != failedHealth) ||
			state == "healthy" && s.last.health != sampleHealthy {
			t.Fatal(verdict, s.last.runtime, w.rows)
		}
	}
	w, s, original := lost(t)
	w.verdicts = []connector.Verdict{connector.TransportUnreachable, connector.TransportHealthy}
	observe(t, s)
	w.wrote(t, failedHealth, healthyAgain)
	if s.last.runtime != original.RuntimeGeneration {
		t.Fatal(s.last.runtime)
	}

	w, s, _ = lost(t)
	w.verdicts = repeated(connector.TransportExited, 1)
	w.hooks["sample"] = func() { signal(t, s, capabilityport.ConnectionChanging) }
	observe(t, s)
	w.wrote(t)
}
