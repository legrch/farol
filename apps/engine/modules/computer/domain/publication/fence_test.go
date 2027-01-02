package publication

import (
	"math"
	"testing"
)

func TestWithdrawalOutlivesEarlierPublication(t *testing.T) {
	var f Fence
	if f.Inactive(0) {
		t.Fatal(f)
	}
	first, ok := f.Withdraw()
	if !ok || !f.Inactive(first) {
		t.Fatal(f)
	}
	f.Activate()
	if !f.Current(first) || !f.Stands(first) || f.Stands(first+1) {
		t.Fatal(f)
	}
	f.Bar()
	f.Published(first)
	if f.Current(first) || f.Stands(first) || !f.Withdrawing {
		t.Fatal(f)
	}
	next, ok := f.Withdraw()
	if f.Activate(); f.Active {
		t.Fatal("activated under a withdrawal", f)
	}
	f.Published(next)
	if !ok || f.Withdrawing || !f.Inactive(next) || f.Inactive(first) {
		t.Fatal(f)
	}
}
func TestExhaustionIsPermanent(t *testing.T) {
	f := Fence{
		Revision: math.MaxUint64,
		Active:   true,
	}
	for range 2 {
		if rev, ok := f.Withdraw(); ok || rev != 0 || !f.Exhausted || f.Active || f.Revision != math.MaxUint64 {
			t.Fatal(f)
		}
	}
}
