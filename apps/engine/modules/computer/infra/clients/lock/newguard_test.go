package lock

import (
	"testing"
)

func TestGuards(t *testing.T) {
	g := Client{}
	if g.NewGuard() == g.NewGuard() {
		t.Fatal("shared gate")
	}
}
