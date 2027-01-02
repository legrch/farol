package dispatch

import (
	"context"
	"strconv"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// OpenLocal joins the launch that the local client may use now.
func (c *Capability) OpenLocal(ctx context.Context) (*Session, error) {
	current, root := c.dependencies.Current, c.dependencies.Root
	if current == nil || root == "" {
		return nil, clientport.ErrNoLaunch
	}
	pointer, err := current.ReadLaunch(ctx)
	if err != nil || pointer == nil || !pointer.Valid() {
		return nil, clientport.ErrNoLaunch
	}
	first := *pointer
	launch, err := c.dependencies.Entry.Load(first.File)
	binding := launch.Opened.Endpoint.Binding
	if err != nil || launch.SHA256 != first.SHA256 || launch.LifecycleRoot != root ||
		binding.RuntimeID != first.RuntimeID || binding.ConnectorGeneration != strconv.FormatUint(first.Generation, 10) ||
		launch.Opened.Commands == authority.FullCommands {
		return nil, clientport.ErrNoLaunch
	}
	launch.Client = identity.ClaudeLocal
	return c.open(ctx, launch, func() error {
		now, err := current.ReadLaunch(ctx)
		if err != nil || now == nil || *now != first {
			return clientport.ErrNoLaunch
		}
		return nil
	})
}
