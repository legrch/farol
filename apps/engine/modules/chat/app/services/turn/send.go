package turn

import "context"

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
