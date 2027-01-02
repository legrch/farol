//go:build unix

package tunnel

import (
	"testing"
	"time"
)

func TestUnownedWaitsForTheLockUnderTheRoot(t *testing.T) {
	root := t.TempDir()
	must(t, (Factory{}).Unowned(root))
	held, err := tryLock(lockFile(root))
	must(t, err)
	defer held.Close()
	stopped := later(func() error { return (Factory{}).Unowned(root) })
	select {
	case err := <-stopped:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	must(t, held.Close())
	must(t, within(t, "stop", stopped))
}
