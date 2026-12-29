package dispatch

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// ObserveCommand asks one turn for its progress. DeadlineMillis bounds the look at
// its page, and is zero where there is no time for one; the steps of a Send have
// their own bounds.
type ObserveCommand struct {
	Handle         string
	DeadlineMillis uint64
}

type ObserveResult struct{}

// Observe takes the one next step of the turn: it asks for the Send of a queued
// one, or looks at the page of one that was sent, never both. A turn that has
// nothing more to ask of a page is left as it is, and so is one whose step is
// under way. A turn that ended without its message is no failure, because its
// result says so. Every other failure of a Send leaves it unknown whether the
// message was sent, and is what a repeat answers.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	// The attempts are read ahead of the state, so that a Send that ends between
	// the two is never followed by a look that the state did not allow. Where the
	// turn stands does not say whether it was given to its Send: another turn's
	// question may have reserved its page.
	attempted, sending, err := s.attempted(cmd.Handle)
	if errors.Is(err, client.ErrNotHandedOut) {
		return &ObserveResult{}, nil
	}
	if err != nil {
		return nil, err
	}
	if sending {
		return &ObserveResult{}, nil
	}
	at, err := s.parts.Turns.Stand(context.WithoutCancel(ctx), cmd.Handle)
	if err != nil {
		return nil, err
	}
	if at.Busy || at.Unsent || at.Released || at.Unknown {
		return &ObserveResult{}, nil
	}
	if attempted {
		// No look begins for a caller that is gone, as no Send does.
		if ctx.Err() != nil {
			return &ObserveResult{}, nil
		}
		if cmd.DeadlineMillis == 0 {
			return nil, ErrNoTime
		}
		// A page still has news of a turn that has its result: that it is quiet.
		err = s.parts.Turns.Observe(ctx, cmd.Handle, cmd.DeadlineMillis)
	} else if !at.Ended {
		_, err = s.Send(ctx, SendCommand{Handle: cmd.Handle})
	}
	if err != nil && !errors.Is(err, client.ErrNotHandedOut) {
		return nil, err
	}
	return &ObserveResult{}, nil
}

// ErrNoTime refuses a look at a page for which the caller left no time. Nothing was
// asked, and the turn goes on.
var ErrNoTime = errors.New("chat_progress_without_time")

// attempted reports whether the turn was given to its Send, whether that Send is
// still under way, and the failure that it or its preparation left.
func (s *Service) attempted(handle string) (attempted, sending bool, err error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	err, attempted = s.attempts[handle]
	return attempted, attempted && s.sending == handle, err
}
