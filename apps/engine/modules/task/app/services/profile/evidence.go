package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// handoffEvidence names a client that reads one turn's evidence.
const handoffEvidence = "handoffEvidence"

// Evidence reads an ended turn over a client of its own: a reply too large for
// its transport must cost neither a running turn's control nor the other reads.
// The client is registered like every other, so Close ends a read in flight.
//
// One such read runs at a time, since each has its own Codex connection, and
// another is given up at once. A client that does not close keeps the place for
// the rest of the lifetime, so that such clients do not add up.
func (h *Handoff) Evidence(ctx context.Context, in capability.HandoffScope, at task.Reference) (clientport.TurnEvidence, error) {
	s := h.profile
	if err := s.serves(ctx, in); err != nil {
		return clientport.TurnEvidence{}, err
	}
	select {
	case s.evidence <- struct{}{}:
	default:
		return clientport.TurnEvidence{}, task.ErrUnavailable
	}
	free := true
	defer func() {
		if free {
			<-s.evidence
		}
	}()
	// What is opened here is closed also when the call is gone.
	lasting := context.WithoutCancel(ctx)
	grant := in.Grant
	s.d.Gate.Lock()
	if s.d.Closed.Load() {
		s.d.Gate.Unlock()
		return clientport.TurnEvidence{}, task.ErrUnavailable
	}
	client, err := s.open(lasting, grant.Selection, func() *capability.HandoffGrant { return grant }, func(context.Context, task.Intent) error {
		return task.ErrUnsupported // Permanently read-only; no Task dispatch authority.
	}, handoffEvidence)
	s.d.Gate.Unlock()
	if err != nil {
		return clientport.TurnEvidence{}, err
	}
	// One that does not close stays registered for Close to report. What it read
	// is no less read.
	defer func() { free = s.release(lasting, client) == nil }()
	reader, ok := client.(clientport.EvidenceReader)
	if !ok {
		return clientport.TurnEvidence{}, task.ErrUnsupported
	}
	return reader.Evidence(ctx, grant.Selection.Binding(), at)
}
