package audit

import "context"

func (s *Service) open() error {
	if s == nil || s.Repository == nil {
		return errUnavailable
	}
	return nil
}

// ready is a context that may still start work.
func ready(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil {
		return errUnavailable
	}
	return nil
}
