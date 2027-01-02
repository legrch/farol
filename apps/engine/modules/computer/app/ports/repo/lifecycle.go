package repo

import (
	"context"
	"time"
)

// LifetimeLock is a held lifetime of one launch root. Releasing it twice does
// nothing.
type LifetimeLock interface {
	Release() error
}

// Lifecycle is the files of the Computer MCP lifetime under one launch root.
// Names are those of the lifecycle directory. A change that may have reached
// the disk fails with an unknown outcome.
type Lifecycle interface {
	// Ensure makes the directory and refuses a root or directory that others
	// can reach.
	Ensure() error
	// Lock ensures the directory and takes the lifetime lock: shared by every
	// member, alone for whoever proves that none lives. It waits up to wait.
	Lock(context.Context, LockParams) (LifetimeLock, error)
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

type LockParams struct {
	Exclusive bool
	Wait      time.Duration
}

// Predecessor bounds the wait for the store and all later locks together.
type Predecessor interface {
	Await(context.Context, time.Duration) (context.Context, error)
	Held(error) bool
}
