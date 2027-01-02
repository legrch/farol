package connector

import (
	"testing"
)

func TestGuards(t *testing.T) {
	g := Guards{}
	if g.NewGuard() == g.NewGuard() {
		t.Fatal("shared gate")
	}
}
