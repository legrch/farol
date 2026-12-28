package repo

import (
	"context"
	"time"
)

// LifetimeLock is a held lifetime of one launch root. Releasing it twice does
// nothing.
type LifetimeLock interface{ Release() error }

// Lifecycle is the files of the Computer MCP lifetime under one launch root.
// Names are those of the lifecycle directory. A change that may have reached
// the disk fails with an unknown outcome.
type Lifecycle interface {
	// Ensure makes the directory and refuses a root or directory that others
	// can reach.
	Ensure() error
	// Lock ensures the directory and takes the lifetime lock: shared by every
	// member, alone for whoever proves that none lives. It waits up to wait.
	Lock(ctx context.Context, exclusive bool, wait time.Duration) (LifetimeLock, error)
	// Marker reports whether a marker is there, and refuses one that is not
	// whole and private.
	Marker(name string) (bool, error)
	// Revocable is Marker for a preparation that a revocation is about to end:
	// one that a write cut short counts too.
	Revocable(name string) (bool, error)
	// Mark makes a marker durably; created is false when a whole one was there.
	Mark(name string) (created bool, err error)
	// Entries lists the directory in byte order.
	Entries() ([]string, error)
	// Unmark unlinks a marker.
	Unmark(name string) error
	// Resume removes the stopping marker, in either of its two forms.
	Resume() error
	Sync() error
	// Fenced lists the execution fence of the same root.
	Fenced() ([]string, error)
	// Identity answers a new random identity.
	Identity() (string, error)
}

// CheckedLifetime owns an existing exclusive lock until Release.
type CheckedLifetime interface {
	LifetimeLock
	Check() error
}

// ClosedLifecycle is the files of a lifetime that can also be claimed whole. L is
// the claim as the files hold it, which may offer its caller more than the check.
type ClosedLifecycle[L CheckedLifetime] interface {
	Lifecycle
	// ClaimClosed takes the existing lifetime lock alone, without a wait. It
	// creates no missing evidence of a previous lifetime.
	ClaimClosed(ctx context.Context) (L, error)
}
