package process

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// Dispatch reserves and spawns the one child and answers its handle. A second
// call answers what the first one did and never spawns again.
func (s *live) Dispatch(ctx context.Context) (string, error) {
	s.gate.Lock()
	if s.refusal != nil {
		err := s.refusal
		s.gate.Unlock()
		return "", err
	}
	if s.pending {
		s.gate.Unlock()
		return "", fail("PROCESS_START_PENDING", false)
	}
	if s.started {
		child, handle, uncertain := s.child, s.handle, s.uncertain
		s.gate.Unlock()
		if uncertain || child == nil || child.Handle() != handle {
			s.gate.Lock()
			s.uncertain = true
			s.gate.Unlock()
			return "", fail("PROCESS_OUTCOME_UNKNOWN", true)
		}
		var response string
		err := s.withCurrent(ctx, func() error { response = handle; return nil })
		if err != nil {
			return "", fail("PROCESS_OUTCOME_UNKNOWN", true)
		}
		return response, nil
	}
	s.pending = true
	s.gate.Unlock()
	finish := func(err error) (string, error) {
		s.gate.Lock()
		s.pending = false
		s.refusal = err
		s.gate.Unlock()
		return "", err
	}
	if err := s.current(ctx); err != nil {
		return finish(err)
	}
	receipt, err := s.reservations.ReserveProcess(ctx, s.intent)
	if errors.Is(err, repoport.ErrOperationRecorded) || err == nil && receipt != nil && receipt.Status == repoport.Existing {
		s.gate.Lock()
		s.recorded = true
		s.gate.Unlock()
	}
	if err != nil || receipt == nil || receipt.Status != repoport.Reserved || !receipt.Intent.Same(s.intent) {
		return finish(fail("PROCESS_RESERVATION_UNKNOWN", true))
	}
	if err = s.current(ctx); err != nil {
		return finish(err)
	}
	// The producer performs the same guard after native preparation. Neither
	// Reserve nor Spawn runs under an app/Computer/Task/Chat inspect gate.
	child, err := s.prepared.Spawn(ctx, clientport.Spawn{
		Deadline: s.intent.Deadline,
		Check:    s.current,
	})
	if err != nil {
		return finish(boundary(err))
	}
	if child == nil {
		return finish(fail("PROCESS_OUTCOME_UNKNOWN", true))
	}
	handle := child.Handle()
	if !identifier(handle) {
		return finish(fail("PROCESS_OUTCOME_UNKNOWN", true))
	}
	s.gate.Lock()
	s.pending = false
	s.started = true
	s.child = child
	s.handle = handle
	s.gate.Unlock()
	// Lost disclosure cannot classify an already dispatched effect as refused.
	// Keep the exact owning child for collection without replaying its start.
	var response string
	err = s.withCurrent(ctx, func() error { response = handle; return nil })
	if err != nil {
		return "", fail("PROCESS_OUTCOME_UNKNOWN", true)
	}
	return response, nil
}
