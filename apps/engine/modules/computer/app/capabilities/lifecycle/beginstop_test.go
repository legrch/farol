//go:build darwin || linux

package lifecycle

import (
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// A waiting read answers a Stop of its owner at once, a Stop written by another
// owner of the root soon after, and says after its patience that there is none.
func TestAStopRaisesWhatAReaderHolds(t *testing.T) {
	s, _, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	observe := func() capabilityport.LaunchState {
		now, err := s.Observe(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	before := observe()
	select {
	case <-before.Raised:
		t.Fatal("a Stop nobody asked for")
	default:
	}
	stop(t, s)
	select {
	case <-before.Raised:
	default:
		t.Fatal("the Stop raised nothing")
	}
	if !observe().Stopping {
		t.Fatal("a standing Stop is not seen")
	}
}
