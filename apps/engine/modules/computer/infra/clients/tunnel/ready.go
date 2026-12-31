//go:build unix

package tunnel

import (
	"context"
)

// Ready probes the endpoint observed for this exact client, and answers false
// once anything about it changed.
func (s *Client) Ready(ctx context.Context) bool {
	current, base := s.endpoint()
	if current == nil || !s.system.ready(ctx, base+"/readyz") {
		return false
	}
	again, same := s.endpoint()
	return again == current && same == base
}
