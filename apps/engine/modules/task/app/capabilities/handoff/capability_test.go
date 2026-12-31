package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewNeedsWhatOpensAndEndsTheLifetime(t *testing.T) {
	if New(parts()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*Dependencies){
		"opening": func(d *Dependencies) { d.Open = nil }, "timeout": func(d *Dependencies) { d.WithTimeout = nil },
		"clock": func(d *Dependencies) { d.Clock = nil }, "deadline": func(d *Dependencies) { d.WithDeadline = nil },
	} {
		d := parts()
		without(&d)
		if New(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

// Without the right to see only the owner calls: where nothing was called, the
// end of the run has no lifetime to end.
func TestNothingCalledWithoutTheRightToSeeEndsNoLifetime(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{"off": {}, "control alone": {Control: true}} {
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
