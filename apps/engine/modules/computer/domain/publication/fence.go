// Package publication defines when a publication can activate or lose authority.
package publication

import "math"

// Fence belongs to one root. The root serializes every transition under F.
type Fence struct {
	Revision                       uint64
	Active, Exhausted, Withdrawing bool
	withdrawingAt                  uint64
}

// Withdraw deactivates even an exhausted fence. Revisions never wrap.
func (f *Fence) Withdraw() (uint64, bool) {
	f.Active = false
	if f.Exhausted || f.Revision == math.MaxUint64 {
		f.Exhausted = true
		return 0, false
	}
	f.Revision++
	return f.Revision, true
}

// Activate admits work at the revision, unless a withdrawal is under way.
func (f *Fence) Activate() {
	if !f.Withdrawing {
		f.Active = true
	}
}

// Stands reports the revision that nothing has withdrawn or withdraws.
func (f Fence) Stands(revision uint64) bool {
	return !f.Exhausted && !f.Withdrawing && f.Revision == revision
}

func (f Fence) Current(revision uint64) bool {
	return f.Active && f.Stands(revision)
}

func (f Fence) Inactive(revision uint64) bool {
	return !f.Active && !f.Exhausted && revision != 0 && f.Revision == revision
}

// Bar blocks readers before a withdrawal waits for admission.
func (f *Fence) Bar() {
	f.Withdrawing, f.withdrawingAt = true, f.Revision
}

// Published clears the bar only for a later publication.
func (f *Fence) Published(revision uint64) {
	if revision > f.withdrawingAt {
		f.Withdrawing = false
	}
}
