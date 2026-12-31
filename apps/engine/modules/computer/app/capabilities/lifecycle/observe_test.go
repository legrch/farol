//go:build darwin || linux

package lifecycle

import (
	"testing"
)

// A confirmation that ends while the state is read is in all of it or in none.
func TestAStopIsNeverBothUnconfirmedAndProven(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	stop(t, s)
	if now := observe(t, s); !now.Unconfirmed || now.Proof != nil || now.Revision != current(s) {
		t.Fatal(now)
	}
	repo.marked = func() {
		if err := confirm(s, 0); err != nil {
			t.Error(err)
		}
	}
	if now := observe(t, s); !now.Stopping || now.Unconfirmed || now.Proof == nil || now.Proof.Stop != now.Revision.Stop {
		t.Fatal(now)
	}
}
