//go:build unix

package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/health"
)

// Polling reads the running tunnel's counters once. A read that gave nothing
// has no numbers; a tunnel that was replaced meanwhile has no read at all.
func (s *Client) Polling(ctx context.Context) *tunnel.Polling {
	current, base := s.endpoint()
	if current == nil {
		return nil
	}
	read := tunnel.Polling{}
	if body, ok := health.Get(ctx, base+"/metrics", health.MaximumMetricsBytes); ok {
		read = health.ParsePolling(body)
	}
	if again, same := s.endpoint(); again != current || same != base {
		return nil
	}
	read.RuntimeGeneration = current.generation
	return &read
}
