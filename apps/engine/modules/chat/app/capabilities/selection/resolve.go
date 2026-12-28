package selection

import (
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Resolve resolves the policy and request through the capability's digester.
func (c *Capability) Resolve(policy domainselection.TaskPolicy, requested domainselection.ModelRequest, profiles []domainselection.BrowserProfile, accountID string) (*domainselection.Capture, error) {
	return resolve(c.digests, policy, requested, profiles, accountID)
}
