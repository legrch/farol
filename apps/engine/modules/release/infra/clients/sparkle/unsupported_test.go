//go:build !darwin || !cgo

package sparkle

import "testing"

func TestPassiveUpdater(t *testing.T) {
	c := New("")
	staged, err := c.Check(t.Context(), nil)
	if staged || err != nil || c.Install(t.Context(), false) != nil || c.Place().Framework {
		t.Fatal("unsupported updater active")
	}
	c.Discard()
}
