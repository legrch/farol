package turn

import (
	"context"

	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Fixture is a test seam over one Ingress for the boot tests that compose it
// with Computer and Task owners. Production code never constructs it. It is
// removed when those tests move out of boot.
type Fixture struct{ s *Ingress }

// FixtureOf returns the test seam of s.
func FixtureOf(s *Ingress) Fixture { return Fixture{s: s} }

// Create admits as chat.conversation.create does, without the wire decoding.
func (f Fixture) Create(ctx context.Context, operation string, input wire.ChatCreate) (*wire.ChatHandle, error) {
	return f.s.create(ctx, operation, input)
}

// Retained counts the retained handles.
func (f Fixture) Retained() int { return f.count().Retained }

// Claimed counts the claimed operation IDs.
func (f Fixture) Claimed() int { return f.count().Claimed }

func (f Fixture) count() *turnsvc.CountResult {
	out, err := f.s.turns.Count(context.Background(), turnsvc.CountQuery{})
	if err != nil {
		panic(err)
	}
	return out
}
