package mutation

import (
	"context"
	"errors"
	"time"
)

var errProcessSafetyUnconfirmed = errors.New("FRESH_SESSION_PROCESS_SAFETY_UNCONFIRMED")

// FreshHistory is what a fresh start learns from retained processes before any
// method is exposed: whether an earlier write may still be running. A start that
// is not fresh inspects nothing. An unreadable history refuses the start.
func (r *Repo) FreshHistory(ctx context.Context, fresh bool, selection SettledSelection) (bool, error) {
	if !fresh {
		return false, nil
	}
	return r.freshHistory(ctx, selection)
}

// UnsettledWrites names each write that the last inspection found still unsettled
// by the key of its record, which stays the same for the life of the record, and
// tells when it was recorded.
func (r *Repo) UnsettledWrites() map[string]time.Time {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.unsettled
}
