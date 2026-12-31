//go:build darwin || linux

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

// The TypeScript fence stayed shut for good once a holder of the mutation
// directory died. Here a fresh start, which holds the lifetime and the
// admission alone, takes an empty one back.
func TestAFreshStartReclaimsAnEmptyMutationDirectory(t *testing.T) {
	s, _, root := fixture(t)
	s.patience = 0
	left := filepath.Join(root, fence.Mutation)
	leave := func() {
		t.Helper()
		if err := os.Mkdir(left, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	archive := func() error {
		_, err := s.Preserve(ctx)
		return err
	}
	// Beside an effect nothing is proven about who made it.
	effect, err := s.Admit(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	leave()
	if err := raise(s, "1", "t"); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
	if err := archive(); !errors.Is(err, domain.ErrFenceBusy) {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); err != nil {
		t.Fatal("a directory was taken beside an effect", err)
	}
	if err := effect.Release(); err != nil {
		t.Fatal(err)
	}

	if err := archive(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the directory stayed", err)
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}

	// One that is not empty is not a holder's: it stays and keeps refusing.
	leave()
	if err := os.WriteFile(filepath.Join(left, "kept"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := archive(); err != nil {
		t.Fatal(err)
	}
	if err := raise(s, "2", "t"); !errors.Is(err, domain.ErrFenceHeld) {
		t.Fatal(err)
	}
}

func TestTheBorrowedHistoryIsTheArchive(t *testing.T) {
	s, _, root := fixture(t)
	if interrupted, err := s.Preserve(ctx); interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	directory := filepath.Join(root, fence.Directory)
	if err := errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "shell-"+fence.Name("c")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := s.Preserve(ctx); !interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	if err := os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := s.Preserve(ctx); interrupted || !errors.Is(err, domain.ErrFenceShell) {
		t.Fatal(interrupted, err)
	}
}
