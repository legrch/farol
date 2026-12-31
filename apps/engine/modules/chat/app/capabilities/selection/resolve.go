package selection

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Resolve resolves the policy and request through the capability's digester.
func (c *Capability) Resolve(policy selection.TaskPolicy, requested selection.ModelRequest, profiles []selection.BrowserProfile, accountID string) (*selection.Capture, error) {
	return resolve(policy, requested, profiles, accountID)
}
