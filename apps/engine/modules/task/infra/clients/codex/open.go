package codex

import (
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// Open hands out the original client itself as the handle, and no handle at all
// rather than a typed nil one.
func (c *ProfileClients) Open(input clientport.OpenParams) (clientport.ProfileClient, error) {
	selection, grant, dispatch := input.Selection, input.Grant, input.Dispatch

	cl, err := c.New(SelectedProfile(selection), grant, dispatch)
	if cl == nil {
		return nil, err
	}
	return cl, err
}
