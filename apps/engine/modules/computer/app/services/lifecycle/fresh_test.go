//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	fences "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// Once the new owner is admitted something has started: history that cannot be
// preserved then leaves the start unknown, never refused.
func TestAFreshStartWhoseHistoryFailsAfterTheAdmissionIsUnknown(t *testing.T) {
	s, _, root := fixture(t)
	directory := filepath.Join(root, "execution-fence")
	admit := func(context.Context) error {
		return errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600))
	}
	_, err := s.Fresh(ctx, FreshCommand{Admit: admit})
	if !errors.Is(err, fences.ErrShell) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestFreshHoldsTheLifetimeThroughTheAdmission(t *testing.T) {
	s, repo, root := fixture(t)
	stop(t, s)
	other, _, _ := at(t, root)
	admit := func(inner error) FreshCommand {
		return FreshCommand{Admit: func(ctx2 context.Context) error {
			if _, err := repo.Repo.Lock(ctx2, false, 0); !errors.Is(err, domain.ErrMember) {
				t.Fatal("a member could join during the admission", err)
			}
			return inner
		}}
	}
	if _, err := other.Fresh(ctx, admit(errDisk)); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	if got := observe(t, other); !got.Unconfirmed {
		t.Fatal("a failed start passed the stop", got)
	}
	result, err := other.Fresh(ctx, admit(nil))
	if err != nil || result.Interrupted {
		t.Fatal(result, err)
	}
	if got := observe(t, other); !got.Stopping || got.Unconfirmed {
		t.Fatal(got)
	}
	if proof, err := other.Proof(ctx, ProofQuery{}); err != nil || proof.Proof != nil {
		t.Fatal("a fresh start acknowledged a stop", proof, err)
	}
}

// The original Stop of an earlier run is released only where no shell command is
// unproven, neither as a marker nor as the history a start made of one. A held
// one keeps its marker, where it fences every tool.
func TestAFreshStartAsksForTheInheritedStopBeforeItArchives(t *testing.T) {
	_, _, root := fixture(t)
	shells := filepath.Join(root, fences.Directory)
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, fences.Shell("left")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	var asked []bool
	pending := true
	start := func(t *testing.T) *FreshResult {
		t.Helper()
		s, _, _ := at(t, root)
		result, err := s.Fresh(ctx, FreshCommand{
			Admit: func(context.Context) error { return nil },
			Inherited: func(_ context.Context, proven bool) (bool, error) {
				asked = append(asked, proven)
				return pending && !proven, nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	marked := func(t *testing.T) bool {
		t.Helper()
		_, repo, _ := at(t, root)
		fenced, err := repo.Fenced()
		if err != nil {
			t.Fatal(err)
		}
		return errors.Is(domain.Clean(fenced), domain.ErrShell)
	}
	for range 2 {
		if result := start(t); !result.Interrupted || !marked(t) {
			t.Fatal("a held stop let its marker become history", result)
		}
	}
	// Without a Stop that waits for it the marker is history as before.
	pending = false
	if result := start(t); !result.Interrupted || marked(t) {
		t.Fatal(result)
	}
	// The history of it still counts for a Stop that a later death leaves.
	start(t)
	if !slices.Equal(asked, []bool{false, false, false, false}) {
		t.Fatal(asked)
	}
}

// What the owner of the stop cannot answer leaves the start unknown: the core
// has started by then.
func TestAFreshStartWhoseInheritedStopCannotBeAskedIsUnknown(t *testing.T) {
	s, _, _ := fixture(t)
	_, err := s.Fresh(ctx, FreshCommand{
		Admit:     func(context.Context) error { return nil },
		Inherited: func(context.Context, bool) (bool, error) { return false, errDisk },
	})
	if !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

// An earlier version published what a cut write left. A revocation or a member's
// marker left so does not close the start.
func TestWhatAnEarlierVersionCutShortLeavesTheStartOpen(t *testing.T) {
	s, _, root := fixture(t)
	if err := prepare(s, a); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		domain.Revoked(a): "",
		domain.Instance("00000000-0000-4000-8000-000000000001"): "",
		domain.Instance("00000000-0000-4000-8000-000000000002"): "1",
	} {
		if err := os.WriteFile(filepath.Join(root, domain.Directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	next, _, _ := at(t, root)
	if err := errors.Join(freshStart(next), prepare(next, b)); err != nil {
		t.Fatal(err)
	}
	stop(t, next)
	if err := confirm(next, 0); err != nil {
		t.Fatal(err)
	}
}
