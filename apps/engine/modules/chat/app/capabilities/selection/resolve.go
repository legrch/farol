package selection

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

// Resolve resolves the policy and request through the capability's digester.
func (c *Capability) Resolve(params capabilityport.ResolveParams) (*selection.Capture, error) {
	return resolve(params.Policy, params.Requested, params.Profiles, params.AccountID)
}
