package tunnel

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// Verify confirms that the executable is still the selected file.
func (c *Capability) Verify(ctx context.Context, executable tunnel.Executable) error {
	owner, err := c.named()
	if err != nil {
		return err
	}
	return owner.Verify(ctx, executable)
}
