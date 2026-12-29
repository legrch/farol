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
	f.Active = true
	if !f.Current(first) {
		t.Fatal(f)
	}
	f.Bar()
	f.Published(first)
	if f.Current(first) || !f.Withdrawing {
		t.Fatal(f)
	}
	next, ok := f.Withdraw()
	f.Published(next)
	if !ok || f.Withdrawing || !f.Inactive(next) || f.Inactive(first) {
		t.Fatal(f)
	}
}
func TestExhaustionIsPermanent(t *testing.T) {
	f := Fence{Revision: math.MaxUint64, Active: true}
	for range 2 {
		if rev, ok := f.Withdraw(); ok || rev != 0 || !f.Exhausted || f.Active || f.Revision != math.MaxUint64 {
			t.Fatal(f)
		}
	}
}
