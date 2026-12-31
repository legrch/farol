package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNothingIsServedWithoutTheRightToSee(t *testing.T) {
	for name, rights := range map[string]task.HandoffRights{"off": {}, "control alone": {Control: true}} {
		s := served(rights, nil)
		if s.Run != nil {
			t.Fatal(name, "composed")
		}
		if c := s.connector(); c.Sees() || c.Controls() || s.Owner() != nil {
			t.Fatal(name, "served")
		}
		if s.ran.Opens != 0 {
			t.Fatal(name, "something ran")
		}
	}
	if NewRun(parts()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*RunDependencies){
		"grants": func(d *RunDependencies) { d.Grants = nil }, "run": func(d *RunDependencies) { d.Run = nil },
		"budget": func(d *RunDependencies) { d.Budget = nil }, "revisions": func(d *RunDependencies) { d.Revisions = nil },
		"clock": func(d *RunDependencies) { d.Clock = nil }, "deadline": func(d *RunDependencies) { d.WithDeadline = nil },
	} {
		d := parts()
		without(&d)
		if NewRun(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}
