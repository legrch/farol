package profile

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Capability) Claim(operationID string, caller capabilityport.HandoffCaller) (func(), error) {
	if !task.ID(operationID) || caller == nil {
		return nil, domain.ErrInvalid
	}
	c.d.Gate.Lock()
	defer c.d.Gate.Unlock()
	if c.d.Closed.Load() {
		return nil, domain.ErrUnavailable
	}
	if c.callers[operationID] != nil {
		return nil, capabilityport.ErrHandoffHeld
	}
	c.callers[operationID] = caller
	return func() {
		c.d.Gate.Lock()
		defer c.d.Gate.Unlock()
		delete(c.callers, operationID)
	}, nil
}
