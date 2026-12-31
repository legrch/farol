package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewNeedsEveryPort(t *testing.T) {
	whole := start(t).d
	for name, missing := range map[string]func(*bound){
		"origin":      func(d *bound) { d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", "" },
		"journal":     func(d *bound) { d.Journal = nil },
		"lifetime":    func(d *bound) { d.Lifetime = nil },
		"grants":      func(d *bound) { d.Grants = nil },
		"access":      func(d *bound) { d.Access = nil },
		"observation": func(d *bound) { d.Observation = nil },
		"revisions":   func(d *bound) { d.Revisions = nil },
		"effects":     func(d *bound) { d.Effects = nil },
		"clock":       func(d *bound) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if s, err := New(d); s != nil || err != task.ErrUnavailable {
			t.Fatal(name, s, err)
		}
	}
}
