package profile

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Evidence reads an ended turn over a client of its own: a reply too large for
// its transport must cost neither a running turn's control nor the other reads.
// The client is registered like every other, so Close ends a read in flight.
//
// One such read runs at a time, since each has its own Codex connection, and
// another is given up at once. A client that does not close keeps the place for
// the rest of the lifetime, so that such clients do not add up.
func (h *Handoff) Evidence(ctx context.Context, in capability.HandoffScope, at task.Reference) (task.TurnEvidence, error) {
	s := h.profile
	if err := s.seal(ctx, &in); err != nil {
		return task.TurnEvidence{}, err
	}
	select {
	case s.evidence <- struct{}{}:
	default:
		return task.TurnEvidence{}, task.ErrUnavailable
	}
	free := true
	defer func() {
		if free {
			<-s.evidence
		}
	}()
	// What is opened here is closed also when the call is gone.
	lasting := context.WithoutCancel(ctx)
	selected := &bound{scope: in.Turn, grant: in.Grant}
	s.d.Gate.Lock()
	if s.d.Closed.Load() {
		s.d.Gate.Unlock()
		return task.TurnEvidence{}, task.ErrUnavailable
	}
	err := selected.open(lasting, s, false)
	if err == nil {
		s.clients[selected.client] = registration{purpose: handoffEvidence}
	}
	s.d.Gate.Unlock()
	if err != nil {
		return task.TurnEvidence{}, err
	}
	client := selected.client
	// One that does not close stays registered for Close to report. What it read
	// is no less read.
	defer func() { free = s.release(lasting, client) == nil }()
	return client.Evidence(ctx, selected.grant.Selection.Binding(), at)
}

// handoffEvidence names a client that reads one turn's evidence.
const handoffEvidence = "handoffEvidence"
