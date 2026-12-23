//go:build !darwin && !linux

package staging

import "testing"

func TestOtherSystemsStageNothing(t *testing.T) {
	if _, err := open(t.TempDir()); err == nil {
		t.Fatal("opened")
	}
}
