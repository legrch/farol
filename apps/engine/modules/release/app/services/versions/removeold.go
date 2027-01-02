package versions

import "context"

// RemoveOld removes every old version the profile keeps.
func (s *Service) RemoveOld(ctx context.Context) error {
	return s.deps.Versions.RemoveOld(ctx)
}
