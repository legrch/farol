package handoff

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// What the opening of the lifetime said is kept, and one without its ports serves
// nothing.
func TestAFailedOpeningIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		want error
	}{
		"unproved":      {domain.ErrState, domain.ErrUnknown},
		"refused":       {domain.ErrUnavailable, domain.ErrUnavailable},
		"without ports": {nil, domain.ErrUnavailable},
	} {
		opens, d := 0, parts()
		d.Open = profileOpener(func(func()) (capabilityport.HandoffParts, error) {
			opens++
			return capabilityport.HandoffParts{}, c.err
		})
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
	for name, missing := range map[string]func(*capabilityport.HandoffParts){
		"origin": func(p *capabilityport.HandoffParts) {
			p.Origin.OwnerID, p.Origin.ProfileID, p.Origin.BackendGeneration = "", "", ""
		},
		"journal":     func(p *capabilityport.HandoffParts) { p.Journal = nil },
		"lifetime":    func(p *capabilityport.HandoffParts) { p.Lifetime = nil },
		"access":      func(p *capabilityport.HandoffParts) { p.Access = nil },
		"observation": func(p *capabilityport.HandoffParts) { p.Observation = nil },
		"effects":     func(p *capabilityport.HandoffParts) { p.Effects = nil },
	} {
		d, ports := parts(), whole
		missing(&ports)
		d.Open = profileOpener(func(func()) (capabilityport.HandoffParts, error) { return ports, nil })
		if out, err := New(d).Open(); out != nil || err != domain.ErrUnavailable {
			t.Fatal(name, out, err)
		}
	}
	d := parts()
	d.Open = profileOpener(func(func()) (capabilityport.HandoffParts, error) { return whole, nil })
	run := New(d)
	first, err := run.Open()
	second, again := run.Open()
	if first == nil || err != nil || again != nil || first != second {
		t.Fatal("not one lifetime", err, again)
	}
}

type profileOpener func(func()) (capabilityport.HandoffParts, error)

func (f profileOpener) Open(launched func()) (capabilityport.HandoffParts, error) {
	return f(launched)
}
