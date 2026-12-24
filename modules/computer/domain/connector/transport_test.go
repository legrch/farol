package connector

import (
	"strconv"
	"testing"
	"time"
)

func TestTransportVerdictAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "transport", func(t *testing.T, input struct {
		Terminal          *TunnelObservation `json:"terminal"`
		RuntimeGeneration string             `json:"runtimeGeneration"`
		Healthy           bool               `json:"healthy"`
	}) any {
		return map[string]any{"verdict": TransportVerdict(input.Terminal, input.RuntimeGeneration, input.Healthy)}
	})
}

func TestOnlyALostTransportLeadsToRecovery(t *testing.T) {
	last := len(SampleDelays) - 1
	for name, test := range map[string]struct {
		verdict Verdict
		sampled bool
		attempt int
		move    Move
	}{
		"healthy":             {TransportHealthy, true, 0, MoveLeave},
		"never sampled":       {TransportExited, false, 0, MoveLeave},
		"never sampled, last": {TransportUnreachable, false, last, MoveLeave},
		"exited at once":      {TransportExited, true, 0, MoveRecover},
		"unknown":             {TransportUnknown, true, 2, MoveRecord},
		"a later word":        {Verdict("later"), true, last, MoveRecord},
		"unreachable":         {TransportUnreachable, true, 0, MoveAgain},
		"unreachable again":   {TransportUnreachable, true, last - 1, MoveAgain},
		"unreachable for all": {TransportUnreachable, true, last, MoveRecover},
	} {
		if move := Judge(test.verdict, test.sampled, test.attempt); move != test.move {
			t.Error(name, move)
		}
	}
}

func TestSleepExpiresAnObservationAndKeepsTheRecovery(t *testing.T) {
	var s Supervision
	epoch := s.Epoch()
	s.Suspend()
	if s.Current(epoch) || !s.Admitted(epoch) || !s.Suspended() || s.Current(s.Epoch()) {
		t.Fatal("sleep expires the observation and keeps the admitted recovery")
	}
	s.Resume()
	if s.Current(epoch) || !s.Admitted(epoch) || !s.Current(s.Epoch()) {
		t.Fatal("waking restores no observation made before the sleep")
	}
	epoch = s.Epoch()
	s.Invalidate()
	if s.Current(epoch) || s.Admitted(epoch) || !s.Current(s.Epoch()) {
		t.Fatal("an invalidation ends both and supervision goes on")
	}
	s.Close()
	if s.Current(s.Epoch()) || s.Admitted(s.Epoch()) || !s.Closed() {
		t.Fatal("a closed supervision admits nothing")
	}
}

func TestARuntimeIsActedOnOnceAndAFullRecordRefuses(t *testing.T) {
	var s Supervision
	if !s.Fresh("first") || !s.Spend("first") || s.Spend("first") || s.Fresh("first") || !s.Fresh("second") {
		t.Fatal("one action for each runtime")
	}
	for i := 1; i < SupervisedLimit; i++ {
		if !s.Spend(strconv.Itoa(i)) {
			t.Fatal("refused below the limit", i)
		}
	}
	if s.Fresh("second") || s.Spend("second") || s.Fresh("first") {
		t.Fatal("a full record admits no runtime and forgets none")
	}
}

// A runtime that keeps being lost is started again three times in ten minutes
// and then no more.
func TestSupervisionRestartsAreBounded(t *testing.T) {
	supervision, start := Supervision{}, time.Unix(1_000, 0)
	for number := range 3 {
		if !supervision.Restart(start.Add(time.Duration(number) * time.Minute)) {
			t.Fatal("restart", number+1)
		}
	}
	if supervision.Restart(start.Add(9 * time.Minute)) {
		t.Fatal("a fourth restart within ten minutes")
	}
	// A refused one is not counted.
	if !supervision.Restart(start.Add(10*time.Minute)) || supervision.Restart(start.Add(10*time.Minute)) {
		t.Fatal("ten minutes after the first")
	}
}

// Each process counts on from what the one before it started.
func TestSupervisionRestartsAreCountedOnAcrossProcesses(t *testing.T) {
	first, start := Supervision{}, time.Unix(1_000, 0)
	if first.Restarts() != (Restarts{}) || !first.Restart(start) || !first.Restart(start.Add(time.Minute)) {
		t.Fatal("the first process", first.Restarts())
	}
	var next Supervision
	next.Inherit(first.Restarts(), start.Add(2*time.Minute))
	if next.Restarts() != first.Restarts() || !next.Restart(start.Add(2*time.Minute)) || next.Restart(start.Add(3*time.Minute)) {
		t.Fatal("the next process", next.Restarts())
	}
	// A clock that was set back does not hold a start off for longer.
	var last Supervision
	last.Inherit(next.Restarts(), start.Add(-time.Hour))
	if last.Restart(start.Add(-time.Hour)) || !last.Restart(start.Add(10*time.Minute-time.Hour)) {
		t.Fatal("after the clock was set back", last.Restarts())
	}
}
