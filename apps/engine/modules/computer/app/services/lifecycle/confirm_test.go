//go:build darwin || linux

package lifecycle

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestAProofThatCannotGiveTheLockUpConfirmsNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.release = errDisk
	if err := confirm(s, 0); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}

// What was asked before a Stop, or of another owner, neither reopens admission
// nor confirms it, and writes nothing.
func TestAnOlderRevisionIsRefusedAndWritesNothing(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	before := current(s)
	stop(t, s)
	if err := confirm(s, 0); err != nil {
		t.Fatal(err)
	}
	for _, seen := range []Revision{before, {Lifetime: "other", Stop: current(s).Stop}, {}} {
		_, err := s.Prepare(ctx, PrepareCommand{Digest: b, Seen: seen})
		if !errors.Is(err, domain.ErrStopped) || failure.Of(err) != failure.Refused {
			t.Fatal(seen, err)
		}
		if _, err := s.Confirm(ctx, ConfirmCommand{Seen: seen}); !errors.Is(err, domain.ErrStop) {
			t.Fatal(seen, err)
		}
	}
	if there, err := repo.Marker(domain.Prepared(b)); there || err != nil {
		t.Fatal("something was written", err)
	}
	if proof, err := s.Proof(ctx, ProofQuery{}); err != nil || proof.Proof == nil || proof.Revision == before {
		t.Fatal("an overtaken call forgot the confirmation", proof, err)
	}
}

func TestANewerStopDuringAProofLeavesItUnconfirmed(t *testing.T) {
	s, repo, _ := fixture(t)
	stop(t, s)
	repo.releasing = func(string) { stop(t, s) }
	if err := confirm(s, 0); !errors.Is(err, domain.ErrStop) {
		t.Fatal(err)
	}
	if got := observe(t, s); !got.Unconfirmed {
		t.Fatal(got)
	}
}
