package turn

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

// SendCommand names the current turn for the dispatch loop.
type SendCommand struct {
	Handle         string
	DeadlineMillis uint64
}

type SendResult struct{}

func (s *Service) Send(ctx context.Context, cmd SendCommand) (*SendResult, error) {
	if err := s.send(ctx, cmd.Handle, nil, cmd.DeadlineMillis); err != nil {
		return nil, err
	}
	return &SendResult{}, nil
}

// Send requires the exact view issued to this peer.
func (r Registry) Send(ctx context.Context, view *View, deadline uint64) error {
	if view == nil {
		return ErrHandleRefused
	}
	return r.Turns.send(ctx, view.Handle, view, deadline)
}

func (s *Service) send(ctx context.Context, handle string, view *View, deadline uint64) error {
	s.parts.Gate.Lock()
	held := s.entries[handle]
	if held == nil || (view != nil && held.view != view) {
		s.parts.Gate.Unlock()
		return ErrHandleRefused
	}
	if held.phase != idle {
		s.parts.Gate.Unlock()
		return capability.ErrBusy
	}
	defer func() {
		s.parts.Gate.Lock()
		held.phase = idle
		s.parts.Gate.Unlock()
	}()
	if held.beforeSend != nil {
		held.phase = checking
		s.parts.Gate.Unlock()
		if err := held.beforeSend(ctx); err != nil {
			return err
		}
		// A replacement may have won while the guard ran outside the gate.
		s.parts.Gate.Lock()
		if s.entries[handle] != held {
			s.parts.Gate.Unlock()
			return ErrHandleRefused
		}
	}
	// Pin only this entry. Other turns remain available throughout browser IO.
	held.phase = sending
	s.parts.Gate.Unlock()
	return held.live.Send(ctx, deadline)
}
