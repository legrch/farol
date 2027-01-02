package folder

import capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// NewlyAdded identifies only the first follow-up of this exact addition.
func (s *Capability) NewlyAdded(params capabilityport.NewlyAddedParams) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if params.WorkspaceID == "" || params.WorkspaceID != s.addedID || params.Generation != s.addedGeneration {
		return false
	}
	s.addedID = ""
	return true
}
