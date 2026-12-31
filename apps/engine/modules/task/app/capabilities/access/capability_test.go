package access_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNewNeedsEveryPort(t *testing.T) {
	e := handofffixture.Start(t)
	whole := access.Dependencies{Origin: e.Grant.Origin, Work: e, Agents: e, Clock: e}
	if c, err := access.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*access.Dependencies){
		"origin": func(d *access.Dependencies) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"work":   func(d *access.Dependencies) { d.Work = nil },
		"agents": func(d *access.Dependencies) { d.Agents = nil },
		"clock":  func(d *access.Dependencies) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if c, err := access.New(d); c != nil || err != task.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
