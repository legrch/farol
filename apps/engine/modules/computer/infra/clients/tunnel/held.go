//go:build unix

package tunnel

import (
	"errors"
	"io/fs"
	"os"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
)

// Held says that a client, or what it started, holds the lock under root. It
// asks once, waits for nothing and signals nothing. Where it cannot be asked the
// lock counts as held.
func (Factory) Held(root string) bool {
	if _, err := os.Lstat(place.LockFile(root)); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	lock, _ := place.TryLock(place.LockFile(root))
	if lock == nil {
		return true
	}
	_ = lock.Close()
	return false
}
