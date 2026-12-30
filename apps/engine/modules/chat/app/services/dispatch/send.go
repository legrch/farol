package dispatch

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// SendCommand names one queued turn.
type SendCommand struct{ Handle string }

// SendResult says whether the message was sent. A turn that was not stays
// queued, and may be asked for again.
type SendResult struct{ Sent bool }

// Send gives the turn a page and sends it. client.ErrNotHandedOut says that the
// message was not sent and that the turn has ended; any other error leaves it
// unknown whether the message was sent. A repeat returns the first attempt's own
// answer and asks the page nothing.
func (s *Service) Send(ctx context.Context, cmd SendCommand) (*SendResult, error) {
	known, free := s.enter(cmd.Handle)
	if known != nil {
		return known.result()
	}
	if !free {
		return &SendResult{}, nil
	}
	defer s.leave()
	sent, err := s.send(ctx, cmd.Handle)
	if err != nil {
		// A page that may be reserved, and a message that may be sent, are not
		// asked for again.
		s.record(cmd.Handle, err)
		return nil, err
	}
	return &SendResult{Sent: sent}, nil
}

// send takes at most two page steps. The turn counts as sent before its page is
// asked. A step that was begun outlives its caller, so that what came of it is
// written; the page's own deadline and the end of its pipe bound it. No step
// begins for a caller that is gone: the turn stays queued.
func (s *Service) send(ctx context.Context, wanted string) (bool, error) {
	step := context.WithoutCancel(ctx)
	if !s.reserved[wanted] {
		if ctx.Err() != nil {
			return false, nil
		}
		handle, full, err := s.parts.Turns.Next(step, s.deadline())
		// The refusal belongs to the turn that ended. The wanted one stays queued.
		if errors.Is(err, client.ErrNotHandedOut) && handle != wanted {
			s.record(handle, err)
			return false, nil
		}
		if err != nil || full {
			return false, err
		}
		if s.reserved[handle] {
			return false, errCrossed
		}
		// The page goes to the oldest queued turn. One that is not the wanted turn
		// keeps it for its own Send, and the wanted one waits for the next question.
		if handle != wanted {
			s.reserved[handle] = true
			return false, nil
		}
	}
	// The caller may have left while the page was prepared. The page stays the
	// turn's.
	if ctx.Err() != nil {
		s.reserved[wanted] = true
		return false, nil
	}
	delete(s.reserved, wanted)
	s.begin(wanted)
	err := s.parts.Turns.Send(step, wanted, s.deadline())
	if errors.Is(err, client.ErrHeldOff) {
		// Nothing was written or asked. The turn has its page and waits on.
		s.undo(wanted)
		s.reserved[wanted] = true
		return false, nil
	}
	return true, err
}

// attempt is what came of an earlier Send.
type attempt struct{ err error }

func (a attempt) result() (*SendResult, error) {
	if a.err != nil {
		return nil, a.err
	}
	return &SendResult{Sent: true}, nil
}

// enter answers the earlier attempt of the turn or takes the page. While another
// step is under way it takes nothing and answers only a failure, which is final:
// an attempt without one may be the step under way.
func (s *Service) enter(handle string) (known *attempt, free bool) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if err := s.attempts[handle]; err != nil {
		return &attempt{err}, false
	}
	if s.busy {
		return nil, false
	}
	if err, sent := s.attempts[handle]; sent {
		return &attempt{err}, false
	}
	s.busy = true
	return nil, true
}

func (s *Service) leave() {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.busy, s.sending = false, ""
}

// begin counts the turn as sent, ahead of its Send.
func (s *Service) begin(handle string) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.attempts[handle], s.sending = nil, handle
}

// undo takes back begin for a Send that did not begin.
func (s *Service) undo(handle string) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	delete(s.attempts, handle)
	s.sending = ""
}

func (s *Service) record(handle string, err error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	s.attempts[handle] = err
}

func (s *Service) deadline() uint64 {
	return s.parts.Clock.NowMillis() + uint64(step.Milliseconds())
}
