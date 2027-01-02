//go:build unix

package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Health reads the tunnel's own report once. The first instance it names is
// kept for the life of this tunnel, for diagnostics only.
func (s *Client) Health(ctx context.Context) *tunnel.Health {
	current, base := s.endpoint()
	if current == nil || s.State().Unresolved {
		return nil
	}
	snapshot := s.system.health(ctx, base)
	again, same := s.endpoint()
	if again != current || same != base || s.State().Unresolved {
		return nil
	}
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if snapshot != nil && current.instance == "" {
		current.instance = snapshot.RuntimeInstanceID
	}
	if current.instance == "" {
		return nil
	}
	return &tunnel.Health{
		RuntimeGeneration:  current.generation,
		ExpectedInstanceID: current.instance,
		Snapshot:           snapshot,
	}
}
