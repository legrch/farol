package start

import (
	"context"
	"testing"

	connector "github.com/legrch/farol/modules/computer/domain/connector"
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

func TestARecoveryWaitsOutASleep(t *testing.T) {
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
