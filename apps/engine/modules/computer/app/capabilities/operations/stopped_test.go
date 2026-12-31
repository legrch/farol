package operations

import (
	"testing"
)

// An end without a start writes nothing.
func TestAnEndWithoutADrainIsNotWritten(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	l.Stopped(true)
	if len(store.entries) != 0 {
		t.Fatal(store.entries)
	}
}
