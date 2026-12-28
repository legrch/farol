package turn

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

// SendCommand is the one Send of a retained turn. View, if any, is what Get
// answered of the turn that the caller means: nothing is sent for another one
// that was retained under its handle since.
type SendCommand struct {
	Handle         string
	View           any
	DeadlineMillis uint64
}

type SendResult struct{}

// Send sends the turn's message once, after the check the turn was retained with.
// After client.ErrNotHandedOut the message was not sent.
func (s *Service) Send(ctx context.Context, cmd SendCommand) (*SendResult, error) {
	held, err := s.find(cmd.Handle)
	if err != nil {
		return nil, err
	}
	if cmd.View != nil && cmd.View != held.view {
		return nil, ErrHandleRefused
	}
	if held.beforeSend != nil {
		if err := held.beforeSend(ctx); err != nil {
			return nil, err
		}
	}
	if err := held.live.Send(ctx, cmd.DeadlineMillis); err != nil {
		return nil, err
	}
	return &SendResult{}, nil
}

// ObserveCommand is one bounded look at the page of a retained turn.
type ObserveCommand struct {
	Handle         string
	DeadlineMillis uint64
}

type ObserveResult struct{}

// Observe takes at most one event. An observation that was held off took nothing
// that is not written, and its event is served again; one that no browser was
// given read nothing, and the turn goes on. Both are answered like one that found
// no news, so that the caller asks again at its own pace: a refusal would end its
// response. The end of the pipe cuts the read itself; what was read is written.
func (s *Service) Observe(ctx context.Context, cmd ObserveCommand) (*ObserveResult, error) {
	held, err := s.find(cmd.Handle)
	if err != nil {
		return nil, err
	}
	err = held.live.Observe(context.WithoutCancel(ctx), cmd.DeadlineMillis)
	if err != nil && !errors.Is(err, capability.ErrBusy) && !errors.Is(err, client.ErrNotHandedOut) {
		return nil, err
	}
	return &ObserveResult{}, nil
}
