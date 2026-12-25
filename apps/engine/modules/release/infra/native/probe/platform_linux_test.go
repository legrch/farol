//go:build linux && farol_linux_desk

package probe

import "testing"

func TestTheDeskBuildObserves(t *testing.T) {
	if !supported() {
		t.Fatal("the desk build observes no process")
	}
}
