package connector

import (
	"testing"
)

func TestLocks(t *testing.T) {
	g := Locks{}
	if g.NewGate() == g.NewGate() {
		t.Fatal("shared gate")
	}
}
