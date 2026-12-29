//go:build darwin || linux

package fence

import (
	"errors"
	"runtime"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// An admission whose holder dropped it is still held: only Release or the end of
// the process gives the lock up.
func TestADroppedAdmissionStillHoldsTheFence(t *testing.T) {
	s, _, _ := fixture(t)
	func() {
		if _, err := s.Acquire(ctx, AcquireCommand{}); err != nil {
			t.Fatal(err)
		}
	}()
	for range 2 {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
	_, err := s.Raise(ctx, RaiseCommand{Operation: domain.Operation{ID: "op", Task: "task"}})
	if !errors.Is(err, domain.ErrBusy) {
		t.Fatal("the dropped admission gave the fence up", err)
	}
}
