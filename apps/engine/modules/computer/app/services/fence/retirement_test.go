//go:build darwin || linux

package fence

import (
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func releaseKept(k *Kept) error {
	_, err := k.Release(ctx, ReleaseKeptCommand{})
	return err
}

func TestADrainIsHeldUntilItIsReleasedOrThePeerGoes(t *testing.T) {
	s, _, _ := fixture(t)
	kept := Keep(s, &closedRecords{settled: true})
	// Under an effect nothing is drained.
	effect, err := s.Acquire(ctx, AcquireCommand{})
	expectKept(t, err, nil)
	expectKept(t, drainKept(kept), domain.ErrBusy)
	expectKept(t, effect.Lock.Release(), nil)

	expectKept(t, drainKept(kept), nil)
	expectKept(t, drainKept(kept), domain.ErrBusy)
	expectKept(t, admitted(t, s), domain.ErrDraining)
	expectKept(t, releaseKept(kept), nil)
	expectKept(t, releaseKept(kept), nil)
	expectKept(t, admitted(t, s), nil)

	expectKept(t, drainKept(kept), nil)
	expectKept(t, kept.Close(), nil)
	expectKept(t, admitted(t, s), nil)
	if err := raise(s, "summary", "task"); err != nil {
		t.Fatal("the drain outlived the peer", err)
	}
	expectKept(t, drainKept(kept), lifecycle.ErrAbsent)
}

// A release that failed is unknown, and the drain counts as given up.
func TestAFailedReleaseGivesTheDrainUp(t *testing.T) {
	s, repo, _ := fixture(t)
	repo.release = errDisk
	kept := Keep(s, &closedRecords{settled: true})
	expectKept(t, drainKept(kept), nil)
	expectKept(t, releaseKept(kept), domain.ErrRelease)
	expectKept(t, releaseKept(kept), nil)
	repo.release = nil
	expectKept(t, drainKept(kept), nil)
	expectKept(t, kept.Close(), nil)
}
