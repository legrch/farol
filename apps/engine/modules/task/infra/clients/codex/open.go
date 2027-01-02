package codex

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Open hands out the original client itself as the handle, and no handle at all
// rather than a typed nil one.
func (c *ProfileClients) Open(selection clientport.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (clientport.ProfileClient, error) {
	cl, err := c.New(SelectedProfile(selection), grant, dispatch)
	if cl == nil {
		return nil, err
	}
	return cl, err
}
