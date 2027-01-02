package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// EvidenceReader reads the evidence of one exact ended turn and sends nothing. A
// running turn is domain.ErrState, and a turn that cannot be read domain.ErrUnknown.
// One reply too large for the transport ends the client's connection, so it is
// asked of a client opened for this read alone. Where ctx has a deadline, a
// reader ends early enough to be closed and its caller to answer.
type EvidenceReader interface {
	Evidence(context.Context, EvidenceParams) (task.TurnEvidence, error)
}

type EvidenceParams struct {
	Binding task.Binding
	At      task.Reference
}
