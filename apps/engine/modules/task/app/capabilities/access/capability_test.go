package access_test

import (
	"testing"

	accesscap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNewNeedsEveryPort(t *testing.T) {
	e := handofffixture.Start(t)
	whole := accesscap.Deps{
		Origin: e.Grant.Origin,
		Work:   e,
		Agents: e,
		Clock:  e,
	}
	if c, err := accesscap.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	for name, missing := range map[string]func(*accesscap.Deps){
		"origin": func(d *accesscap.Deps) {
			d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", ""
		},
		"work":   func(d *accesscap.Deps) { d.Work = nil },
		"agents": func(d *accesscap.Deps) { d.Agents = nil },
		"clock":  func(d *accesscap.Deps) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if c, err := accesscap.New(d); c != nil || err != domain.ErrUnavailable {
			t.Fatal(name, c, err)
		}
	}
}
