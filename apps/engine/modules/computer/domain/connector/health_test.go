package connector

import (
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

func TestPollingIsRecentStaleOrLost(t *testing.T) {
	const now = uint64(1700000000000)
	at := func(age uint64) *uint64 { last := now - age; return &last }
	never, future := uint64(0), now+1
	for name, row := range map[string]struct {
		last  *uint64
		state PollingState
		age   int64
	}{
		"not reported":         {nil, PollingUnknown, -1},
		"none succeeded":       {&never, PollingNoSuccess, -1},
		"this instant":         {at(0), PollingRecent, 0},
		"under a second":       {at(999), PollingRecent, 0},
		"the last recent":      {at(90000), PollingRecent, 90},
		"the first stale":      {at(90001), PollingStale, 90},
		"a day old":            {at(86400000), PollingStale, 86400},
		"later than the clock": {&future, PollingUnknown, -1},
	} {
		state, age := JudgePolling(row.last, now)
		if state != row.state || (age == nil) != (row.age < 0) || age != nil && int64(*age) != row.age {
			t.Errorf("%s: %s %v", name, state, age)
		}
	}
}

func TestOnlyTheReadyRuntimeOfThePresentSettingsIsChecked(t *testing.T) {
	for name, row := range map[string]struct {
		change func(*Settings)
		asked  string
		want   error
	}{
		"the ready runtime":       {func(*Settings) {}, "run", nil},
		"none is saved":           {func(s *Settings) { s.Connector.Runtime = nil }, "", domain.ErrConnectorAppNotReady},
		"unreachable":             {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnreachable }, "run", domain.ErrConnectorAppNotReady},
		"unknown":                 {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown }, "run", domain.ErrConnectorAppNotReady},
		"another build":           {func(s *Settings) { s.Connector.Runtime.BuildID = "other" }, "run", domain.ErrConnectorAppNotReady},
		"other folders":           {func(s *Settings) { s.Computer.Generation++ }, "run", domain.ErrConnectorAppNotReady},
		"another connector":       {func(s *Settings) { s.Connector.Generation++ }, "run", domain.ErrConnectorAppNotReady},
		"the window shows an old": {func(*Settings) {}, "old", domain.ErrConnectorAppChanged},
		"the window shows none":   {func(*Settings) {}, "", domain.ErrConnectorAppChanged},
	} {
		settings := observed(t, fresh(), RuntimeReady)
		row.change(&settings)
		if got := AdmitHealth(settings, "build", row.asked); got != row.want {
			t.Errorf("%s: %v, want %v", name, got, row.want)
		}
	}
}

func TestASampleIsHealthyFailedOrNoEvidence(t *testing.T) {
	still := func(*Settings) {}
	seen := func(state, runtime string) *TunnelObservation {
		return &TunnelObservation{
			State:             state,
			RuntimeGeneration: runtime,
		}
	}
	running := seen("running", "run")
	for name, row := range map[string]struct {
		change func(*Settings)
		sample HealthSample
		want   error
	}{
		"ready and polled": {still, HealthSample{
			Seen:   running,
			Ready:  true,
			Polled: "run",
		}, nil},
		"not ready":        {still, HealthSample{Seen: running}, domain.ErrConnectorDoctor},
		"no tunnel at all": {still, HealthSample{}, domain.ErrConnectorDoctor},
		"another runtime runs": {still, HealthSample{
			Seen:   seen("running", "other"),
			Ready:  true,
			Polled: "other",
		}, domain.ErrConnectorDoctor},
		"it exited": {still, HealthSample{Seen: seen("exited", "run")}, domain.ErrConnectorExited},
		"it exited after it said so": {still, HealthSample{
			Seen:   seen("exited", "run"),
			Ready:  true,
			Polled: "run",
		}, domain.ErrConnectorExited},
		"its end is unknown": {still, HealthSample{
			Seen:   seen("outcome_unknown", "run"),
			Ready:  true,
			Polled: "run",
		}, domain.ErrConnectorUnknown},
		"another runtime exited": {still, HealthSample{
			Seen:  seen("exited", "other"),
			Ready: true,
		}, domain.ErrConnectorAppChanged},
		"the end of another is lost": {still, HealthSample{Seen: seen("outcome_unknown", "other")}, domain.ErrConnectorAppChanged},
		"no counters": {still, HealthSample{
			Seen:  running,
			Ready: true,
		}, domain.ErrConnectorAppChanged},
		"counters of another": {still, HealthSample{
			Seen:   running,
			Ready:  true,
			Polled: "other",
		}, domain.ErrConnectorAppChanged},
		"the runtime was withdrawn": {func(s *Settings) { s.Connector.Runtime = nil }, HealthSample{Seen: running}, domain.ErrConnectorAppChanged},
		"the runtime was replaced":  {func(s *Settings) { s.Connector.Runtime.RuntimeGeneration = "next" }, HealthSample{Seen: running}, domain.ErrConnectorAppChanged},
		"the folders changed":       {func(s *Settings) { s.Computer.Generation++ }, HealthSample{Seen: running}, domain.ErrConnectorAppChanged},
		"the connector changed":     {func(s *Settings) { s.Connector.Generation++ }, HealthSample{Seen: running}, domain.ErrConnectorAppChanged},
		"it became unknown meanwhile": {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown },
			HealthSample{
				Seen:   running,
				Ready:  true,
				Polled: "run",
			}, domain.ErrConnectorAppChanged},
	} {
		settings := observed(t, fresh(), RuntimeReady)
		row.change(&settings)
		row.sample.Runtime = "run"
		if got := JudgeHealth(settings, row.sample); got != row.want {
			t.Errorf("%s: %v, want %v", name, got, row.want)
		}
	}
}

func TestTransportVerdictAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "transport", func(t *testing.T, input struct {
		Terminal          *tunnelObservationRow `json:"terminal"`
		RuntimeGeneration string                `json:"runtimeGeneration"`
		Healthy           bool                  `json:"healthy"`
	}) any {
		return map[string]any{"verdict": TransportVerdict((*TunnelObservation)(input.Terminal), input.RuntimeGeneration, input.Healthy)}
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
