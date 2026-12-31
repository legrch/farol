package access_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNewNeedsEveryPort(t *testing.T) {
	e := handofffixture.Start(t)
	whole := access.Deps{Origin: e.Grant.Origin, Work: e, Agents: e, Clock: e}
	if c, err := access.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*access.Deps){
		"origin": func(d *access.Deps) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"work":   func(d *access.Deps) { d.Work = nil },
		"agents": func(d *access.Deps) { d.Agents = nil },
		"clock":  func(d *access.Deps) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if c, err := access.New(d); c != nil || err != task.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
