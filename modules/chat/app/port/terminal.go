package port

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/handoff"
)

// TerminalObservation is the host's trusted terminal facts of one original
// child, as record-native-terminal received them: digests and the exit code
// keep their wire spellings, which the recording judges.
type TerminalObservation struct {
	HandoffID, ReceiptDigest, AckDigest string
	BackendGeneration                   string
	HostLifetimeID, ChildLaunchID       string
	ExitCode, Signal                    string
	Forced                              bool
}

// HandoffRecorder records one terminal observation of an acknowledged
// publication as a provisional step, which the caller settles by whether the
// host confirmed the reply.
type HandoffRecorder interface {
	ObserveTerminal(ctx context.Context, t handoff.Terminal) (HandoffPreparation, error)
}

// HandoffRecorders opens the handoff owner over an open store as a recorder.
type HandoffRecorders interface {
	Open(HandoffStore) (HandoffRecorder, error)
}
