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
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

// A fresh start of the core is past the Stop an earlier owner left; any other
// start leaves it standing.
func TestAFreshStartPassesAnInheritedStop(t *testing.T) {
	earlier, _, root := fixture(t)
	if err := prepare(earlier, a); err != nil {
		t.Fatal(err)
	}
	stop(t, earlier)
	lifetime, _, _ := at(t, root)
	unconfirmed := func() bool { t.Helper(); return observe(t, lifetime).Unconfirmed }
	started := 0
	start := func(context.Context) error { started++; return nil }
	if err := beginOf(lifetime, ctx, false, false, start); err != nil || !unconfirmed() {
		t.Fatal("an ordinary start passed the Stop", err)
	}
	held := func(context.Context) error {
		if _, err := lifetime.Join(ctx, a); !errors.Is(err, domain.ErrLifecycleMember) {
			t.Fatal("a member was not kept out of the start", err)
		}
		return errDisk
	}
	if err := beginOf(lifetime, ctx, true, false, held); !errors.Is(err, errDisk) || !unconfirmed() {
		t.Fatal("a failed start passed the Stop", err)
	}
	if err := beginOf(lifetime, ctx, true, false, start); err != nil || unconfirmed() {
		t.Fatal("a fresh start left the Stop unconfirmed", err)
	}
	// A launch without a state directory has no root to pass anything in.
	if err := beginOf(nil, ctx, true, true, start); err != nil || started != 3 {
		t.Fatal(started, err)
	}
	if err := beginOf(nil, ctx, false, false, func(context.Context) error { return errDisk }); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
}

// A closed-lifetime claim excludes a fresh core before its admission callback.

// Once the new owner is admitted something has started: history that cannot be
// preserved then leaves the start unknown, never refused.
func TestAFreshStartWhoseHistoryFailsAfterTheAdmissionIsUnknown(t *testing.T) {
	s, _, root := fixture(t)
	directory := filepath.Join(root, "execution-fence")
	admit := func(context.Context) error {
		return errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600))
	}
	err := s.Begin(ctx, true, false, admit, nil)
	if !errors.Is(err, domain.ErrFenceShell) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
}

func TestFreshHoldsTheLifetimeThroughTheAdmission(t *testing.T) {
	s, files, root := fixture(t)
	stop(t, s)
	other, _, _ := at(t, root)
	admit := func(inner error) error {
		return other.Begin(ctx, true, false, func(ctx2 context.Context) error {
			if _, err := files.Repo.LockLifetime(ctx2, repoport.LockLifetimeParams{
				Exclusive: false,
				Wait:      0,
			}); !errors.Is(err, domain.ErrLifecycleMember) {
				t.Fatal("a member could join during the admission", err)
			}
			return inner
		}, nil)
	}
	if err := admit(errDisk); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
	if got := observe(t, other); !got.Unconfirmed {
		t.Fatal("a failed start passed the stop", got)
	}
	err := admit(nil)
	if err != nil || observe(t, other).Interrupted {
		t.Fatal(observe(t, other), err)
	}
	if got := observe(t, other); !got.Stopping || got.Unconfirmed {
		t.Fatal(got)
	}
	if proof := observe(t, other).Proof; proof != nil {
		t.Fatal("a fresh start acknowledged a stop", proof)
	}
}

// The original Stop of an earlier run is released only where no shell command is
// unproven, neither as a marker nor as the history a start made of one. A held
// one keeps its marker, where it fences every tool.
func TestAFreshStartAsksForTheInheritedStopBeforeItArchives(t *testing.T) {
	_, _, root := fixture(t)
	shells := filepath.Join(root, fence.Directory)
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, "shell-"+fence.Name("left")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	var asked []bool
	pending := true
	start := func(t *testing.T) capabilityport.LaunchState {
		t.Helper()
		s, _, _ := at(t, root)
		err := s.Begin(ctx, true, false, func(context.Context) error { return nil }, func(_ context.Context, proven bool) (bool, error) {
			asked = append(asked, proven)
			return pending && !proven, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return observe(t, s)
	}
	marked := func(t *testing.T) bool {
		t.Helper()
		_, files, _ := at(t, root)
		fenced, err := files.ListFences()
		if err != nil {
			t.Fatal(err)
		}
		return errors.Is(lifecycle.Clean(fenced), domain.ErrLifecycleShell)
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
	err := s.Begin(ctx, true, false, func(context.Context) error { return nil }, func(context.Context, bool) (bool, error) { return false, errDisk })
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
		lifecycle.Revoked(a): "",
		lifecycle.Instance("00000000-0000-4000-8000-000000000001"): "",
		lifecycle.Instance("00000000-0000-4000-8000-000000000002"): "1",
	} {
		if err := os.WriteFile(filepath.Join(root, lifecycle.Directory, name), []byte(content), 0o600); err != nil {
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
