//go:build !darwin && !linux

package lease

import "context"

// Held is never taken on this system.
type Held struct{}

func (l *Lease) Acquire(context.Context) (*Held, bool, error) {
	return nil, false, ErrUnavailable
}

func (h *Held) Verify() error { return ErrLost }

func (h *Held) Release() error { return nil }
