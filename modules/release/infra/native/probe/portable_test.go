//go:build !darwin && !linux

package probe

import "testing"

func TestPortableBoundaryObservesNothing(t *testing.T) {
	var b nativeBoundary
	if b.prepare(2, nil, nil) != nil || b.absent(2) {
		t.Fatal("portable boundary claimed an observation")
	}
}
