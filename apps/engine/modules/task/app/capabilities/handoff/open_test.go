package handoff

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct{ err, want error }{
		"unproved": {domain.ErrState, domain.ErrUnknown}, "refused": {domain.ErrUnavailable, domain.ErrUnavailable}, "without ports": {nil, domain.ErrUnavailable},
	} {
		opens, d := 0, parts()
		d.Open = func(func()) (capability.HandoffParts, error) { opens++; return capability.HandoffParts{}, c.err }
		run := New(d)
		for range 2 {
			if out, err := run.Open(); out != nil || err != c.want {
				t.Fatal(name, out, err)
			}
		}
		if opens != 1 {
			t.Fatal(name, "opened", opens)
		}
	}
}

// A lifetime that is not there is refused as any other missing port is.
func TestAnOpeningWithoutItsLifetimeServesNothing(t *testing.T) {
	e := handofffixture.Start(t)
	whole := e.Ports(e.Saved, func() {})
	for name, missing := range map[string]func(*capability.HandoffParts){
		"origin": func(p *capability.HandoffParts) {
			p.Origin.OwnerID, p.Origin.ProfileID, p.Origin.BackendGeneration = "", "", ""
		},
		"journal":     func(p *capability.HandoffParts) { p.Journal = nil },
		"lifetime":    func(p *capability.HandoffParts) { p.Lifetime = nil },
		"access":      func(p *capability.HandoffParts) { p.Access = nil },
		"observation": func(p *capability.HandoffParts) { p.Observation = nil },
		"effects":     func(p *capability.HandoffParts) { p.Effects = nil },
	} {
		d, ports := parts(), whole
		missing(&ports)
		d.Open = func(func()) (capability.HandoffParts, error) { return ports, nil }
		if out, err := New(d).Open(); out != nil || err != domain.ErrUnavailable {
			t.Fatal(name, out, err)
		}
	}
	d := parts()
	d.Open = func(func()) (capability.HandoffParts, error) { return whole, nil }
	run := New(d)
	first, err := run.Open()
	second, again := run.Open()
	if first == nil || err != nil || again != nil || first != second {
		t.Fatal("not one lifetime", err, again)
	}
}
