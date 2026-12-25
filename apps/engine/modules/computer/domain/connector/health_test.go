package connector

import "testing"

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
		"none is saved":           {func(s *Settings) { s.Connector.Runtime = nil }, "", RefusedAppNotReady},
		"unreachable":             {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnreachable }, "run", RefusedAppNotReady},
		"unknown":                 {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown }, "run", RefusedAppNotReady},
		"another build":           {func(s *Settings) { s.Connector.Runtime.BuildID = "other" }, "run", RefusedAppNotReady},
		"other folders":           {func(s *Settings) { s.Computer.Generation++ }, "run", RefusedAppNotReady},
		"another connector":       {func(s *Settings) { s.Connector.Generation++ }, "run", RefusedAppNotReady},
		"the window shows an old": {func(*Settings) {}, "old", RefusedAppChanged},
		"the window shows none":   {func(*Settings) {}, "", RefusedAppChanged},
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
		return &TunnelObservation{State: state, RuntimeGeneration: runtime}
	}
	running := seen("running", "run")
	for name, row := range map[string]struct {
		change func(*Settings)
		sample HealthSample
		want   error
	}{
		"ready and polled":           {still, HealthSample{Seen: running, Ready: true, Polled: "run"}, nil},
		"not ready":                  {still, HealthSample{Seen: running}, RefusedDoctor},
		"no tunnel at all":           {still, HealthSample{}, RefusedDoctor},
		"another runtime runs":       {still, HealthSample{Seen: seen("running", "other"), Ready: true, Polled: "other"}, RefusedDoctor},
		"it exited":                  {still, HealthSample{Seen: seen("exited", "run")}, RefusedExited},
		"it exited after it said so": {still, HealthSample{Seen: seen("exited", "run"), Ready: true, Polled: "run"}, RefusedExited},
		"its end is unknown":         {still, HealthSample{Seen: seen("outcome_unknown", "run"), Ready: true, Polled: "run"}, RefusedUnknown},
		"another runtime exited":     {still, HealthSample{Seen: seen("exited", "other"), Ready: true}, RefusedAppChanged},
		"the end of another is lost": {still, HealthSample{Seen: seen("outcome_unknown", "other")}, RefusedAppChanged},
		"no counters":                {still, HealthSample{Seen: running, Ready: true}, RefusedAppChanged},
		"counters of another":        {still, HealthSample{Seen: running, Ready: true, Polled: "other"}, RefusedAppChanged},
		"the runtime was withdrawn":  {func(s *Settings) { s.Connector.Runtime = nil }, HealthSample{Seen: running}, RefusedAppChanged},
		"the runtime was replaced":   {func(s *Settings) { s.Connector.Runtime.RuntimeGeneration = "next" }, HealthSample{Seen: running}, RefusedAppChanged},
		"the folders changed":        {func(s *Settings) { s.Computer.Generation++ }, HealthSample{Seen: running}, RefusedAppChanged},
		"the connector changed":      {func(s *Settings) { s.Connector.Generation++ }, HealthSample{Seen: running}, RefusedAppChanged},
		"it became unknown meanwhile": {func(s *Settings) { s.Connector.Runtime.State = RuntimeUnknown },
			HealthSample{Seen: running, Ready: true, Polled: "run"}, RefusedAppChanged},
	} {
		settings := observed(t, fresh(), RuntimeReady)
		row.change(&settings)
		row.sample.Runtime = "run"
		if got := JudgeHealth(settings, row.sample); got != row.want {
			t.Errorf("%s: %v, want %v", name, got, row.want)
		}
	}
}
