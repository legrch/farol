//go:build unix

package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
)

// Verify confirms that the path is the canonical selected file with the
// selected digest. It runs nothing.
func (s *Client) Verify(_ context.Context, selected tunnel.Executable) error {
	return executable.Verify(selected)
}
