//go:build unix

package tunnel

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
)

// Held asks once: nothing where no start made the lock, and otherwise whether
// somebody holds it now.
func TestHeldSaysWhetherTheLockIsTaken(t *testing.T) {
	root := t.TempDir()
	if (Factory{}).Held(root) || exists(place.LockFile(root)) {
		t.Fatal("held where no lock was ever made")
	}
	held, err := place.TryLock(place.LockFile(root))
	must(t, err)
	if !(Factory{}).Held(root) {
		t.Fatal("a taken lock reads as free")
	}
	must(t, held.Close())
	if (Factory{}).Held(root) || (Factory{}).Held(root) {
		t.Fatal("a free lock reads as held, or the question keeps it")
	}
}
