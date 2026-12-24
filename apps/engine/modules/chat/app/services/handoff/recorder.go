package handoff

import (
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// Recorder lends the handoff owner's terminal recording to the inspection
// service, which takes it as its recorder port instead of importing this
// service. It holds no state.
type Recorder struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Recorder) Open(store repo.HandoffStore) (capability.HandoffRecorder, error) {
	service, err := New(store)
	if err != nil {
		return nil, err
	}
	return owner{service}, nil
}

var _ capability.HandoffRecorders = Recorder{}
