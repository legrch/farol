package client

import (
	"context"
	"errors"
)

var (
	ErrLeaseUnsafe      = errors.New("lease is not private")
	ErrLeaseUnavailable = errors.New("lease is unavailable")
	ErrLeaseLost        = errors.New("lease is no longer held")
)

// Lease excludes competing work across processes. The kernel releases it on exit.
type Lease interface {
	// Acquire takes the lease for the admission of work. While another holder,
	// in this process or another, has it, busy is true with no hold and no
	// error. The wait for it honours the context.
	Acquire(ctx context.Context) (*AcquireResult, error)
}

type AcquireResult struct {
	Hold Hold
	Busy bool
}

// Hold is one taken lease.
type Hold interface {
	// Verify refuses with ErrLeaseLost once this is not the one holder.
	Verify() error
	// Release gives the lease up, once. It is given up even when an error is
	// reported.
	Release() error
}
