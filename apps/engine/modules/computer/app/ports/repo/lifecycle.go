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
	// EnsureDirectory makes the directory and refuses a root or directory that others
	// can reach.
	EnsureDirectory() error
	// LockLifetime ensures the directory and takes the lifetime lock: shared by every
	// member, alone for whoever proves that none lives. It waits up to wait.
	LockLifetime(context.Context, LockLifetimeParams) (LifetimeLock, error)
	// HasMarker reports whether a marker is there, and refuses one that is not
	// whole and private.
	HasMarker(name string) (bool, error)
	// HasRevocableMarker is Marker for a preparation that a revocation is about to end:
	// one that a write cut short counts too.
	HasRevocableMarker(name string) (bool, error)
	// CreateMarker makes a marker durably; created is false when a whole one was there.
	CreateMarker(name string) (created bool, err error)
	// ListMarkers lists the directory in byte order.
	ListMarkers() ([]string, error)
	// DeleteMarker unlinks a marker.
	DeleteMarker(name string) error
	// DeleteStoppingMarker removes the stopping marker, in either of its two forms.
	DeleteStoppingMarker() error
	SyncDirectory() error
	// ListFences lists the execution fence of the same root.
	ListFences() ([]string, error)
	// NewIdentity answers a new random identity.
	NewIdentity() (string, error)
}

type LockLifetimeParams struct {
	Exclusive bool
	Wait      time.Duration
}

// Predecessor bounds the wait for the store and all later locks together.
type Predecessor interface {
	AwaitStore(context.Context, time.Duration) (context.Context, error)
	IsStoreHeld(error) bool
}
