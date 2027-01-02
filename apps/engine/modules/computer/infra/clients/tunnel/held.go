//go:build unix

package tunnel

import (
	"errors"
	"io/fs"
	"os"
)

// Held says that a client, or what it started, holds the lock under root. It
// asks once, waits for nothing and signals nothing. Where it cannot be asked the
// lock counts as held.
func (Factory) Held(root string) bool {
	if _, err := os.Lstat(lockFile(root)); errors.Is(err, fs.ErrNotExist) {
		return false
	}
	lock, _ := tryLock(lockFile(root))
	if lock == nil {
		return true
	}
	_ = lock.Close()
	return false
}
