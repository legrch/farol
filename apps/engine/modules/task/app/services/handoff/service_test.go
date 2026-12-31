package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestNewNeedsEveryPort(t *testing.T) {
	whole := start(t).d
	for name, missing := range map[string]func(*Dependencies){
		"origin":      func(d *Dependencies) { d.Origin.OwnerID, d.Origin.ProfileID, d.Origin.BackendGeneration = "", "", "" },
		"journal":     func(d *Dependencies) { d.Journal = nil },
		"lifetime":    func(d *Dependencies) { d.Lifetime = nil },
		"grants":      func(d *Dependencies) { d.Grants = nil },
		"access":      func(d *Dependencies) { d.Access = nil },
		"observation": func(d *Dependencies) { d.Observation = nil },
		"revisions":   func(d *Dependencies) { d.Revisions = nil },
		"effects":     func(d *Dependencies) { d.Effects = nil },
		"clock":       func(d *Dependencies) { d.Clock = nil },
	} {
		d := whole
		missing(&d)
		if s, err := New(d); s != nil || err != task.ErrUnavailable {
			t.Fatal(name, s, err)
		}
	}
}
