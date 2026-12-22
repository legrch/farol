package process

import "testing"

func TestObservationCompletionKeepsCleanupEvidenceApart(t *testing.T) {
	base := Observation{Root: RootExited, Waited: true, OutputDrained: true, GroupCleanup: CleanupConfirmed, DescendantCleanup: CleanupConfirmed}
	for name, test := range map[string]struct {
		change func(*Observation)
		want   State
	}{
		"confirmed without a supervisor": {func(*Observation) {}, Terminal},
		"confirmed supervised exit":      {func(o *Observation) { o.Supervisor = SupervisorExited }, Terminal},
		"unverified supervised exit": {func(o *Observation) {
			o.Supervisor, o.DescendantCleanup = SupervisorExited, CleanupUnverified
		}, Exited},
		"unverified without a supervisor": {func(o *Observation) { o.DescendantCleanup = CleanupUnverified }, Unknown},
		"pending cleanup": {func(o *Observation) {
			o.Supervisor, o.GroupCleanup = SupervisorExited, CleanupPending
		}, Unknown},
		"running supervisor": {func(o *Observation) { o.Supervisor = SupervisorRunning }, Unknown},
		"unknown supervisor": {func(o *Observation) { o.Supervisor = SupervisorUnknown }, Unknown},
		"running root":       {func(o *Observation) { o.Root = RootRunning }, Unknown},
		"not waited":         {func(o *Observation) { o.Waited = false }, Unknown},
		"undrained":          {func(o *Observation) { o.OutputDrained = false }, Unknown},
	} {
		o := base
		test.change(&o)
		if got := o.Completed(); got != test.want {
			t.Error(name, got)
		}
	}
}
