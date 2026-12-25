package client

import (
	"context"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lease"
)

// The read-only current-startup-Data dependency. Its success never
// establishes approval to read or execute.

type LeaseAnchor interface {
	// Requalify requires the original held descriptors and the current boot/
	// runtime epoch to remain unchanged. It does not renew permissions.
	Requalify(context.Context) error
	// Check opens candidate directories without following symlinks; no native fd
	// escapes. The returned classification is not authorization.
	Check(context.Context, string) (domain.Candidate, error)
	// Close consumes the lease exactly once, including on close failure.
	Close() error
}

type LeaseAcquirer interface {
	Acquire(context.Context) (LeaseAnchor, error)
}
