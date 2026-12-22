//go:build !darwin && !linux

// Package fresh holds the native claim of a fresh Chat session. This platform
// has none.
package fresh

import (
	"context"
	"errors"

	"github.com/legrch/farol/pkg/profile"
)

// Session is never held on this platform.
type Session struct{}

// Acquire refuses every root.
func Acquire(context.Context, profile.Root, string) (*Session, error) {
	return nil, errors.New("FRESH_SESSION_UNSUPPORTED")
}

// Root is empty: there is no session.
func (*Session) Root() profile.Root { return profile.Root{} }

// Verify never confirms a claim.
func (*Session) Verify() error { return errors.New("FRESH_SESSION_UNSUPPORTED") }

// Close has nothing to release.
func (*Session) Close() error { return nil }
