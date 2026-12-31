package handoff

import (
	"testing"

	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestTheOwnersRunNeedsEveryPort(t *testing.T) {
	whole := func() RunDependencies {
		e := start(t)
		return RunDependencies{Run: &handofffixture.Run{Parts: &e.parts}, Ways: &handofffixture.OwnerWay{E: e.Engine}, Budget: handofffixture.Deadlines(), Clock: e}
	}
	if NewRun(whole()) == nil {
		t.Fatal("not composed")
	}
	for name, without := range map[string]func(*RunDependencies){
		"run": func(d *RunDependencies) { d.Run = nil }, "ways": func(d *RunDependencies) { d.Ways = nil },
		"budget": func(d *RunDependencies) { d.Budget = nil }, "clock": func(d *RunDependencies) { d.Clock = nil },
	} {
		d := whole()
		without(&d)
		if NewRun(d) != nil {
			t.Fatal("composed without", name)
		}
	}
}
