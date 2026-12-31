package observation_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/observation"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNewNeedsEveryPort(t *testing.T) {
	e := handofffixture.Start(t)
	whole := observation.Dependencies{Origin: e.Grant.Origin, Journal: e.Records, Lifetime: e.Served, Access: e.Access, Grants: e.Saved, Clock: e}
	if c, err := observation.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*observation.Dependencies){
		"origin": func(d *observation.Dependencies) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"journal":  func(d *observation.Dependencies) { d.Journal = nil },
		"lifetime": func(d *observation.Dependencies) { d.Lifetime = nil },
		"access":   func(d *observation.Dependencies) { d.Access = nil },
		"grants":   func(d *observation.Dependencies) { d.Grants = nil },
		"clock":    func(d *observation.Dependencies) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if c, err := observation.New(d); c != nil || err != task.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
