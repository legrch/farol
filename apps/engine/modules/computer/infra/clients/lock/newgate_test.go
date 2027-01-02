package lock

import (
	"testing"
)

func TestLocks(t *testing.T) {
	g := Client{}
	if g.NewGate() == g.NewGate() {
		t.Fatal("shared gate")
	}
}
