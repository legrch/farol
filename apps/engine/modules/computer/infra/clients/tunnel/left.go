//go:build unix

package tunnel

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
)

// Left asks that question alone and stops nothing.
func (s *Client) Left(ctx context.Context) error {
	return s.awaitLeft(ctx)
}

// awaitLeft answers for a client this supervisor does not own: one an earlier
// backend left, or one that got out of its group. It holds the lock. Its end is
// waited for as a start waits, it is never signalled, and nothing becomes final.
// Where no start ever made the lock there is nothing to ask.
func (s *Client) awaitLeft(ctx context.Context) error {
	if _, err := os.Lstat(place.LockFile(s.config.Root)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	lock, err := s.awaitLock(ctx, nil, nil)
	if errors.Is(err, errClientHeld) {
		return errClientHeld
	}
	if err != nil {
		return errStopUnconfirmed
	}
	_ = lock.Close()
	return nil
}
