package handoff

import (
	"context"

	"github.com/legrch/farol/modules/chat/app/port"
)

// Recorder lends the handoff owner's terminal recording to the inspection
// service, which takes it as its recorder port instead of importing this
// service. It holds no state.
type Recorder struct{}

// Open returns New's owner or its error, never a nil owner with nil error.
func (Recorder) Open(store port.HandoffStore) (port.HandoffRecorder, error) {
	service, err := New(store)
	if err != nil {
		return nil, err
	}
	return terminalRecorder{service}, nil
}

// terminalRecorder is the owner as the recorder port: it also returns the
// published Terminated head, which the caller delivers after its reply.
type terminalRecorder struct{ service *Service }

func (r terminalRecorder) ObserveTerminal(ctx context.Context, t port.HandoffTerminal) ([32]byte, error) {
	return r.service.observeTerminal(ctx, t)
}

var _ port.HandoffRecorders = Recorder{}
