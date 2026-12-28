//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	mutations "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
)

func drainKept(k *Kept) error {
	_, err := k.Drain(ctx, DrainCommand{})
	return err
}

func releaseKept(k *Kept) error {
	_, err := k.Release(ctx, ReleaseKeptCommand{})
	return err
}

// expectKept holds the error of a call; nil is a call that was done.
func expectKept(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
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

// A mutation of an earlier release that is not settled, or that cannot be read,
// refuses the drain, each with its own answer. No fence stays behind: a member
// works on, a phase can be raised, and the drain is taken once all is settled.
func TestADrainRefusedOverAnEarlierMutationHoldsNothing(t *testing.T) {
	for want, left := range map[error]closedRecords{
		domain.ErrUnsettled: {},
		domain.ErrRecords:   {settled: true, err: errDisk},
	} {
		t.Run(want.Error(), func(t *testing.T) {
			s, _, _ := fixture(t)
			records := left
			// It is asked while nobody else can work.
			records.check = func() { expectKept(t, admitted(t, s), domain.ErrDraining) }
			kept := Keep(s, &records)
			for range 2 {
				expectKept(t, drainKept(kept), want)
				expectKept(t, admitted(t, s), nil)
			}
			if err := raise(s, "summary", "task"); err != nil {
				t.Fatal("a refused drain kept the fence", err)
			}
			if _, err := s.Lower(ctx, LowerCommand{OperationID: "summary"}); err != nil {
				t.Fatal(err)
			}
			records.settled, records.err = true, nil
			expectKept(t, drainKept(kept), nil)
			expectKept(t, releaseKept(kept), nil)
			expectKept(t, admitted(t, s), nil)
		})
	}
}

// The records are those under the launch root itself.
func TestADrainReadsTheRecordsOfTheLaunchRoot(t *testing.T) {
	s, _, root := fixture(t)
	kept := Keep(s, mutations.Retired{Root: root})
	directory := filepath.Join(root, "mutations")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, ".pending.tmp"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	expectKept(t, drainKept(kept), domain.ErrUnsettled)
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	expectKept(t, drainKept(kept), domain.ErrRecords)
	if err := errors.Join(os.Chmod(directory, 0o700), os.Remove(filepath.Join(directory, ".pending.tmp"))); err != nil {
		t.Fatal(err)
	}
	expectKept(t, drainKept(kept), nil)
	expectKept(t, kept.Close(), nil)
}

// recordsFunc is what the mutations of an earlier release answer.
type recordsFunc func() (bool, error)

func (f recordsFunc) Settled(context.Context) (bool, error) { return f() }

// A fence that could not be given up after the refusal is not called released.
func TestARefusedDrainSaysWhenItsFenceStays(t *testing.T) {
	s, _, root := fixture(t)
	kept := Keep(s, recordsFunc(func() (bool, error) {
		return false, os.WriteFile(filepath.Join(root, domain.Mutation, "kept"), nil, 0o600)
	}))
	err := drainKept(kept)
	expectKept(t, err, domain.ErrRelease)
	if errors.Is(err, domain.ErrUnsettled) {
		t.Fatal("the refusal was answered over the failed release", err)
	}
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

// A phase that stands refuses the drain with its own code.
func TestADrainIsRefusedUnderAPhase(t *testing.T) {
	s, _, _ := fixture(t)
	if err := raise(s, "summary", "task"); err != nil {
		t.Fatal(err)
	}
	expectKept(t, drainKept(Keep(s, &closedRecords{settled: true})), domain.ErrActive)
}
