package host

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// errResources refuses a start whose executables are not told or cannot be
// checked.
var errResources = failure.New(failure.Refused, "CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED")

// Resources checks and names the execution resources. The check runs outside
// the lock of the facts.
func (c *Capability) Resources(ctx context.Context) (clientport.TunnelResources, error) {
	c.mu.Lock()
	told := c.held.Resources.Clone()
	c.mu.Unlock()
	if told == nil || c.bundle.Verify(ctx, clientport.VerifyBundleParams{
		Directory:  told.Directory,
		Executable: told.Executable,
	}) != nil {
		return clientport.TunnelResources{}, errResources
	}
	return clientport.TunnelResources{
		Executable: told.Executable,
		Directory:  told.Directory,
	}, nil
}
