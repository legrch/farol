package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]Rights{"off": {}, "control alone": {Control: true}} {
		s := served(rights, nil)
		if s.Run != nil {
			t.Fatal(name, "composed")
		}
		if c := s.connector(); c.Sees() || c.Controls() || s.Owner() != nil {
			t.Fatal(name, "served")
		}
		s.Settle(context.Background())
		if err := s.Retire(context.Background()); err != nil || s.retired.Load() != 0 || s.opens != 0 {
			t.Fatal(name, "something ran", err)
		}
	}
	if NewRun(parts()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*RunDependencies){
		"grants": func(d *RunDependencies) { d.Grants = nil }, "opening": func(d *RunDependencies) { d.Open = nil },
		"budget": func(d *RunDependencies) { d.Budget = nil }, "retire": func(d *RunDependencies) { d.Retire = nil },
		"clock": func(d *RunDependencies) { d.Clock = nil }, "deadline": func(d *RunDependencies) { d.WithDeadline = nil },
	} {
		d := parts()
		without(&d)
		if NewRun(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct{ err, want error }{
		"unproved": {task.ErrState, task.ErrUnknown}, "refused": {task.ErrUnavailable, task.ErrUnavailable}, "without ports": {nil, task.ErrUnavailable},
	} {
		opens, d := 0, parts()
		d.Open, d.Ways = func(func()) (Dependencies, error) { opens++; return Dependencies{}, c.err }, &handofffixture.OwnerWay{}
		run := NewRun(d)
		for range 2 {
			if out, err := run.Over((&slotted{}).slot()).List(context.Background(), ListQuery{}); out != nil || err != c.want {
				t.Fatal(name, out, err)
			}
			if out, err := run.Owner().List(context.Background()); out != nil || err != c.want {
				t.Fatal(name, "owner", out, err)
			}
		}
		if opens != 2 {
			t.Fatal(name, "opened", opens)
		}
	}
}

// A lifetime that is not there is refused as any other missing port is.
func TestAnOpeningWithoutItsLifetimeServesNothing(t *testing.T) {
	d, whole := parts(), start(t).d
	whole.Lifetime = nil
	d.Rights.Control, d.Open = true, func(func()) (Dependencies, error) { return whole, nil }
	run := NewRun(d)
	for name, change := range changes {
		if _, err := change(context.Background(), run.Over((&slotted{}).slot())); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}
