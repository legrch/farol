package handoff

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// retirementCells is the lifetime a Retirement runs in.
type retirementCells struct {
	gate     trackingGate
	freezes  int
	releases int
	freeze   error
	release  error
}

func (c *retirementCells) retirement(t *testing.T, owner *Service) *Retirement {
	t.Helper()
	var retirement *Retirement
	retirement = NewRetirement(RetirementDependencies{Gate: &c.gate, Owner: owner, Binding: binding(),
		Freeze: func(context.Context) (repo.CleanRetirement, error) {
			c.freezes++
			if !retirement.attempted || !c.gate.inside {
				t.Fatal("froze before the claim or outside the gate")
			}
			if c.freeze != nil {
				return nil, c.freeze
			}
			return &fixtureOrigin{receipt: receipt(binding())}, nil
		},
		Release: func() error {
			c.releases++
			if !c.gate.inside {
				t.Fatal("released outside the gate")
			}
			return c.release
		},
	})
	return retirement
}
