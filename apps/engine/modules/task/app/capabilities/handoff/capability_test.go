package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Without the right to see only the owner calls: where nothing was called, the
// end of the run has no lifetime to end.
func TestNothingCalledWithoutTheRightToSeeEndsNoLifetime(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{
		"off":           {},
		"control alone": {Control: true},
	} {
		s := served(rights)
		s.Settle(context.Background())
		if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 {
			t.Fatal(name, "something ran", err)
		}
		s = served(rights)
		held(t, s.Capability, false)()
		if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 1 {
			t.Fatal(name, "a call was taken", err, s.retired.Load())
		}
	}
}
