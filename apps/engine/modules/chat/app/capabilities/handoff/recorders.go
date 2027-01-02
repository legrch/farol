package handoff

import (
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Recorders lends the handoff owner's terminal recording to the inspection
// service, which takes it as its recorder port instead of building the owner
// itself. It holds no state.
type Recorders struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Recorders) Open(store repoport.HandoffStore) (capabilityport.HandoffRecorder, error) {
	owner, err := New(store)
	if err != nil {
		return nil, err
	}
	return owner, nil
}

var _ capabilityport.HandoffRecorders = Recorders{}
