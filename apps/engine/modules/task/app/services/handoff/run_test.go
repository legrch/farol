package handoff

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/budget"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// occupied is a lifetime another call never leaves.
type occupied struct {
	capability.HandoffLifetime
	entered chan struct{}
}

func (o occupied) Hold(ctx context.Context) (func(), error) {
	close(o.entered)
	<-ctx.Done()
	return nil, task.ErrUnavailable
}

func TestAWaitForATurnEndsWithTheExecutionAndLeavesItsCall(t *testing.T) {
	over, waited, inside := make(chan struct{}), make(chan error, 1), make(chan struct{})
	ctx := budget.Ending(t.Context(), over)
	go func() {
		_, err := patient{occupied{entered: inside}, handofffixture.Deadlines()}.Hold(ctx)
		waited <- err
	}()
	<-inside
	select {
	case err := <-waited:
		t.Fatal("the wait ended by itself", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(over)
	select {
	case err := <-waited:
		if err != task.ErrUnavailable || ctx.Err() != nil {
			t.Fatal(err, ctx.Err())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wait outlived the Stop")
	}
}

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
		d.Open, d.Ways = func() (Dependencies, error) { opens++; return Dependencies{}, c.err }, &handofffixture.OwnerWay{}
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
	d.Rights.Control, d.Open = true, func() (Dependencies, error) { return whole, nil }
	run := NewRun(d)
	for name, change := range changes {
		if _, err := change(context.Background(), run.Over((&slotted{}).slot())); err != task.ErrUnavailable {
			t.Fatal(name, err)
		}
	}
}
