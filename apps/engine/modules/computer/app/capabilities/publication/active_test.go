package publication

import (
	"testing"
)

func TestActiveReportsOnlyTheExactActiveRevision(t *testing.T) {
	g := newHarness(t).svc
	active := func(fence uint64) bool {
		return g.Active(fence)
	}
	fence, _ := g.withdraw()
	if active(fence) {
		t.Fatal("withdrawn fence active")
	}
	_ = activate(g, fence)
	if !active(fence) || active(fence+1) {
		t.Fatal("active revision")
	}
	g.activation.Exhausted = true
	if active(fence) {
		t.Fatal("exhausted fence active")
	}
}
