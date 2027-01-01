package scratch

import (
	"context"
	"errors"
)

// Close is one terminal decision. Missing joins refuse release and remain sticky;
// callers must gather both original facts BEFORE calling. With both supplied,
// cancellation and changed/unknown observations still retain all artifacts
// and release only the original pins, in reverse order. No descriptor is reopened
// or retried, including EINTR/unknown close results. Repeated Close returns the
// identical result. Inspection errors and close errors are both preserved.
func (q *Repo) Close(ctx context.Context, joined Joined) (Retention, error) {
	if q == nil || q.owner == nil {
		return Retention{}, fail(Invalid)
	}
	s := q.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return s.retained, s.closeErr
	}
	s.closing = true
	if !joined.ClientsExited || !joined.CallsReturned {
		s.retained.Observation = JoinMissing
		s.closeErr = fail(JoinMissing)
		return s.retained, s.closeErr
	}
	observation := s.failure
	if observation == nil && s.retained.Qualified {
		// The clients work here and leave their own files: a Codex makes a
		// folder under its home at every start. Content is kept, not judged.
		observation = s.checkPins(ctx, true)
	}
	if observation != nil {
		var f *Failure
		if errors.As(observation, &f) {
			s.retained.Observation = f.Code
		}
	}
	s.closeErr = observation
	s.retained.Released = true
	for i := len(s.dirs) - 1; i >= 0; i-- {
		fd := s.dirs[i].FD
		s.dirs[i].FD = -1
		if s.os.Close(fd) != nil {
			s.retained.Released = false
		}
	}
	if !s.retained.Released {
		// Put the unknown release first so errors.As also fails closed when an
		// earlier inspection failure is retained in the same error tree.
		s.closeErr = errors.Join(fail(CloseUnknown), s.closeErr)
	}
	return s.retained, s.closeErr
}
