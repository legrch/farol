package custody

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

var errKeys = errors.New(codeStore)

var _ capabilityport.StartKeys = (*Capability)(nil)

// Reference names the saved key for the tunnel client, never the key. It returns
// nil where none is saved. Without an owner, which is a launch with no state
// directory, no key is named. It first removes the copies of one that an
// engine which died left; one that stays keeps nobody from starting. It takes no
// turn: a start asks it under the reservation which every key change holds, so no
// key is being stored beside it.
func (c *Capability) Reference(context.Context) (*string, error) {
	if c == nil {
		return nil, errKeys
	}
	_ = c.deps.Keys.SweepCredentials()
	stored, err := c.deps.Keys.HasCredential()
	if err != nil || !stored {
		return nil, err
	}
	reference, err := c.deps.Keys.ReferenceCredential()
	if err != nil {
		return nil, err
	}
	return &reference, nil
}
