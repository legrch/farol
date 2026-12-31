package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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
	out, err := s.State(context.WithoutCancel(ctx), StateQuery{Handle: cmd.Handle})
	// Work in flight held the question off, and nothing else is said.
	if errors.Is(err, capability.ErrBusy) {
		return &ObserveResult{}, nil
	}
	if err != nil {
		return nil, err
	}
	// Unsent: the turn ended without its message, so no page has news of it.
	at := out.State
	if at.Unsent || at.Released || at.Phase == string(turn.Unknown) {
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
		err = s.look(ctx, cmd.Handle, cmd.DeadlineMillis)
	} else if !at.HasResult {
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
	s.parts.Pages.Lock()
	defer s.parts.Pages.Unlock()
	err, attempted = s.attempts[handle]
	return attempted, attempted && s.sending == handle, err
}

// look takes at most one event of the page of a turn that was sent. An
// observation that was held off took nothing that is not written, and its event is
// served again; one that no browser was given read nothing, and the turn goes on.
// Both are answered like one that found no news, so that the caller asks again at
// its own pace: a refusal would end its response. The end of the pipe cuts the
// read itself; what was read is written.
func (s *Service) look(ctx context.Context, handle string, deadline uint64) error {
	held, err := s.find(handle)
	if err != nil {
		return err
	}
	err = held.live.Observe(context.WithoutCancel(ctx), deadline)
	if err != nil && !errors.Is(err, capability.ErrBusy) && !errors.Is(err, client.ErrNotHandedOut) {
		return err
	}
	return nil
}
