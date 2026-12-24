package fresh

import (
	"context"

	"github.com/legrch/farol/pkg/profile"
)

// The launcher's startup mode decides whether a start has a session at all. A
// start without one has a nil Session, which these operations accept.

// Start claims a session for a fresh start and answers with its new Chat root.
// Any other start mode claims nothing and keeps root.
func Start(ctx context.Context, startupMode string, root profile.Root, generation string) (*Session, profile.Root, error) {
	if startupMode != "fresh" {
		return nil, root, nil
	}
	session, err := Acquire(ctx, root, generation)
	if err != nil {
		return nil, root, err
	}
	return session, session.Root(), nil
}

// StoreMode is the mode this start's Chat stores open in. A session's root is
// new, so its stores are always created; otherwise the launcher's mode stands.
func (s *Session) StoreMode(launchMode string) string {
	if s == nil {
		return launchMode
	}
	return "create"
}

// Reverify reports whether a session claimed by this start is still held. A
// start without a session has no claim to lose.
func (s *Session) Reverify() error {
	if s == nil {
		return nil
	}
	return s.Verify()
}
