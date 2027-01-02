//go:build unix

package tunnel

import "testing"

// Held asks once: nothing where no start made the lock, and otherwise whether
// somebody holds it now.
func TestHeldSaysWhetherTheLockIsTaken(t *testing.T) {
	root := t.TempDir()
	if (Factory{}).Held(root) || exists(lockFile(root)) {
		t.Fatal("held where no lock was ever made")
	}
	held, err := tryLock(lockFile(root))
	must(t, err)
	if !(Factory{}).Held(root) {
		t.Fatal("a taken lock reads as free")
	}
	must(t, held.Close())
	if (Factory{}).Held(root) || (Factory{}).Held(root) {
		t.Fatal("a free lock reads as held, or the question keeps it")
	}
}
