package publication

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// Commit installs an admission under the same fence as a publication, and
// activates that fence when activate is set.
func (s *Capability) Commit(params capabilityport.CommitParams) error {
	fence := params.Fence
	activate := params.Activate
	install := params.Install

	return s.commit(fence, activate, install)
}
