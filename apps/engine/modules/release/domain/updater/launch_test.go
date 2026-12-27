package updater

import (
	"strings"
	"testing"
)

func TestApplyLaunchEvidence(t *testing.T) {
	id := strings.Repeat("a", 32)
	pid, zero, failed, refused := 123, 0, -2, 70
	check := func(l Launch, want LaunchDecision) {
		t.Helper()
		if got := l.Decide(); got != want {
			t.Fatalf("launch %+v: got %d want %d", l, got, want)
		}
	}
	live := Launch{OperationID: id, Status: "ready", PID: &pid, Correlated: true, Phase: WaitingForExit}
	check(live, MayQuit)
	closed := Launch{OperationID: id, Status: "continued", PID: &pid, Correlated: true, Closed: true, Phase: ClosedPredecessorReady, Released: true, Continued: true}
	check(closed, Transferred)
	done := closed
	done.Status = "terminal"
	done.Exit = &LaunchExit{Code: &zero, Terminal: &Outcome{OperationID: id, Kind: Succeeded, Phase: "verified"}}
	check(done, Applied)
	no := live
	no.Status, no.Phase, no.Reason = "refused", RefusedPhase, "process_identity"
	no.Exit = &LaunchExit{Code: &refused, Terminal: &Outcome{OperationID: id, Kind: Refused, Phase: RefusedPhase, Code: no.Reason}}
	check(no, RefusedBeforeMutation)
	for _, l := range []Launch{live, closed, done, no} {
		x := l
		x.Correlated = false
		check(x, LaunchUnknown)
		x = l
		x.PID = nil
		check(x, LaunchUnknown)
		x = l
		x.Status = "outcome_unknown"
		check(x, LaunchUnknown)
		x = l
		x.Phase = ""
		check(x, LaunchUnknown)
		if l.Closed {
			x = l
			x.Continued = false
			check(x, LaunchUnknown)
			x = l
			x.Released = false
			check(x, LaunchUnknown)
		}
		if l.Exit != nil {
			x = l
			x.Exit = nil
			check(x, LaunchUnknown)
			e := *l.Exit
			x.Exit = &e
			e.Signal = "SIGTERM"
			check(x, LaunchUnknown)
			e.Signal = ""
			e.ProtocolError = "helper_executable_changed"
			check(x, LaunchUnknown)
			e.ProtocolError = ""
			term := *e.Terminal
			e.Terminal = &term
			term.OperationID = strings.Repeat("b", 32)
			check(x, LaunchUnknown)
			term.OperationID = id
			term.Phase = "rolled_back"
			check(x, LaunchUnknown)
		}
	}
	live.Closed = true
	check(live, LaunchUnknown)
	closed.Closed = false
	check(closed, LaunchUnknown)
	no.Reason = "another"
	check(no, LaunchUnknown)
	for _, reason := range []string{"helper_spawn_failed", "helper_preflight_failed", "helper_go_core_required", "owner_home_invalid", "promotion_lease_unconfirmed", "spawn_record_required", "helper_lifetime_unavailable", "quit_deadline_expired", "quit_effect_not_allowed"} {
		e := &LaunchExit{ProtocolError: reason}
		if reason == "helper_spawn_failed" {
			e.Code = &failed
		}
		l := Launch{OperationID: id, Status: "not_started", Reason: reason, Exit: e}
		check(l, NeverStarted)
		l.PID = &pid
		check(l, LaunchUnknown)
		l.PID = nil
		e.Code = &zero
		check(l, LaunchUnknown)
		e.Code = nil
		e.ProtocolError = "lost"
		check(l, LaunchUnknown)
	}
	for _, reason := range []string{"", "helper_spawn_unknown", "spawn_record_failed", "process_identity", "helper_lifetime_unknown"} {
		check(Launch{OperationID: id, Status: "not_started", Reason: reason, Exit: &LaunchExit{ProtocolError: reason}}, LaunchUnknown)
	}
}

func TestNotStartedDecidesOnlyForItsOwnReasons(t *testing.T) {
	id, errno, exited := strings.Repeat("a", 32), -2, 1
	for _, tc := range []struct {
		not  NotStarted
		want LaunchDecision
	}{
		{NotStarted{Reason: "helper_spawn_failed", Code: &errno}, NeverStarted},
		{NotStarted{Reason: "helper_preflight_failed"}, NeverStarted},
		{NotStarted{Reason: "quit_deadline_expired"}, NeverStarted},
		{NotStarted{Reason: "quit_effect_not_allowed"}, NeverStarted},
		{NotStarted{Reason: "helper_spawn_failed"}, LaunchUnknown},
		{NotStarted{Reason: "helper_spawn_failed", Code: &exited}, LaunchUnknown},
		{NotStarted{Reason: "helper_preflight_failed", Code: &errno}, LaunchUnknown},
		{NotStarted{Reason: "helper_spawn_unknown"}, LaunchUnknown},
		{NotStarted{}, LaunchUnknown},
	} {
		if got := tc.not.Launch(id).Decide(); got != tc.want || tc.not.Error() != tc.not.Reason {
			t.Errorf("%+v: got %d want %d", tc.not, got, tc.want)
		}
	}
}
