package work

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

// WaitQuery names the work that Begin started.
type WaitQuery struct{ Work string }

// WaitResult is where the work is. Result is that of the task's own operation, only
// when it is done, and Failure is there only when it failed.
type WaitResult struct {
	State    State
	Stage    Stage
	Received int64
	Result   any
	Failure  *delivery.Failure
}

// Wait answers once the work ended or moved on, more of an archive arrived, or ctx
// ended, which changes nothing about the work.
func (s *Service) Wait(ctx context.Context, query WaitQuery) (*WaitResult, error) {
	s.Gate.Lock()
	w := s.last
	if w == nil || w.id != query.Work {
		w = s.aside
	}
	s.Gate.Unlock()
	if w == nil || w.id != query.Work {
		return nil, ErrOtherWork
	}
	tick, stop := s.Timers.Timer(s.every)
	defer func() { stop() }()
	for {
		s.Gate.Lock()
		moved, changed := w.over || w.stage != w.told, w.changed
		s.Gate.Unlock()
		if moved {
			return s.tell(w), nil
		}
		select {
		case <-w.done:
		case <-changed:
		case <-ctx.Done():
			return s.tell(w), nil
		case <-tick:
			s.Gate.Lock()
			more := w.received != w.toldReceived
			s.Gate.Unlock()
			if more {
				return s.tell(w), nil
			}
			tick, stop = s.Timers.Timer(s.every)
		}
	}
}

// State is where a work is.
type State string

// The states.
const (
	Running State = "running"
	Done    State = "done"
	Failed  State = "failed"
)

// Stage is what a running download does; other work has none.
type Stage string

// The stages.
const (
	Transferring Stage = "transferring"
	Verifying    Stage = "verifying"
)

func (s *Service) tell(w *work) *WaitResult {
	s.Gate.Lock()
	defer s.Gate.Unlock()
	w.told, w.toldReceived = w.stage, w.received
	state := Running
	switch {
	case w.failure != nil:
		state = Failed
	case w.over:
		state = Done
	}
	return &WaitResult{State: state, Stage: w.stage, Received: w.received, Result: w.result, Failure: w.failure}
}
