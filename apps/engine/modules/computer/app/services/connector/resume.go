package connector

import "context"

// ResumeCommand takes over the released participant sealed at construction.
type ResumeCommand struct{}

// ResumeResult is empty: an error is the only other answer.
type ResumeResult struct{}

// Resume replaces Publish for an owner whose launch reuses the participant an
// earlier owner of the same backend lifetime and connector generation published
// and released. It is attempted ONCE with the same gates as Publish, but writes
// nothing: the journal must read back that exact live participant. A revoked,
// missing or differently sealed participant leaves this owner unavailable.
func (s *Service) Resume(ctx context.Context, _ ResumeCommand) (*ResumeResult, error) {
	if err := s.publish(ctx, true); err != nil {
		return nil, err
	}
	return &ResumeResult{}, nil
}
