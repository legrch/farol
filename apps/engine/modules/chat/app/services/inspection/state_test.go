package inspection

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func stateHarness() *harness {
	return &harness{
		life:  &repo.RecoveryLifecycleInspection{Scope: journal.Scope{ProfileID: "profile", BackendGeneration: "g"}, SnapshotDigest: [32]byte{1}, Version: 3, WriteCount: 4, TurnCount: 5, PlanCount: 6, Incarnations: []string{"g"}},
		empty: &recovery.ComputerEmptyInspection{Root: recovery.ComputerRoot{Path: computerRoot.Path, Device: 11, Inode: 15, OwnerUID: 20}, MutationsDevice: 11, MutationsInode: 17, LockDevice: 11, LockInode: 18},
	}
}

func TestStateObservesChatThenComputerThenRechecksTheRoots(t *testing.T) {
	h := stateHarness()
	result, err := h.service().State(context.Background(), StateQuery{Profile: profile})
	if err != nil || result == nil {
		t.Fatal(err)
	}
	requireEvents(t, h, "qualify", "lifecycle inspect", "empty", "profile close")
	if h.rootsCalls != 2 || result.Computer != computerRoot || result.Chat != chatRoot || result.Lifecycle.PlanCount != 6 || result.Lifecycle.Version != 3 || result.Mutations != *h.empty {
		t.Fatalf("result %+v after %d root reads", result, h.rootsCalls)
	}
}

func TestStateRefusesAnEndedContextBeforeQualification(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, cancelled} {
		h := stateHarness()
		if result, err := h.service().State(ctx, StateQuery{Profile: profile}); result != nil || err != errInvalid {
			t.Fatal(result, err)
		}
		requireEvents(t, h)
	}
}

// Every refusal returns its error unchanged, or the injected Unavailable for a
// missing value or a changed root, and still closes the qualified profile.
func TestStateReturnsEachRefusalAndClosesTheProfile(t *testing.T) {
	failure := errors.New("failure")
	for _, c := range []struct {
		name   string
		change func(*harness)
		want   error
		events []string
	}{
		{"qualify", func(h *harness) { h.fail = map[string]error{"qualify": failure} }, failure, []string{"qualify"}},
		{"roots", func(h *harness) { h.fail = map[string]error{"roots": failure} }, failure, []string{"qualify", "profile close"}},
		{"lifecycle", func(h *harness) { h.fail = map[string]error{"lifecycle inspect": failure} }, failure, []string{"qualify", "lifecycle inspect", "profile close"}},
		{"no-lifecycle", func(h *harness) { h.life = nil }, errUnavailable, []string{"qualify", "lifecycle inspect", "profile close"}},
		{"computer", func(h *harness) { h.fail = map[string]error{"empty": failure} }, failure, []string{"qualify", "lifecycle inspect", "empty", "profile close"}},
		{"no-computer", func(h *harness) { h.empty = nil }, errUnavailable, []string{"qualify", "lifecycle inspect", "empty", "profile close"}},
		{"moved", func(h *harness) { h.movedAfter = 2 }, errUnavailable, []string{"qualify", "lifecycle inspect", "empty", "profile close"}},
		{"computer-moved", func(h *harness) { h.computerMovedAfter = 2 }, errUnavailable, []string{"qualify", "lifecycle inspect", "empty", "profile close"}},
		{"close", func(h *harness) { h.fail = map[string]error{"profile close": failure} }, failure, []string{"qualify", "lifecycle inspect", "empty", "profile close"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := stateHarness()
			c.change(h)
			result, err := h.service().State(context.Background(), StateQuery{Profile: profile})
			if result != nil || err != c.want {
				t.Fatal(result, err)
			}
			requireEvents(t, h, c.events...)
		})
	}
}

func TestStateRefusesAContextThatEndedDuringTheObservation(t *testing.T) {
	h := stateHarness()
	ctx, cancel := context.WithCancel(context.Background())
	h.visit = func(event string) {
		if event == "empty" {
			cancel()
		}
	}
	if result, err := h.service().State(ctx, StateQuery{Profile: profile}); result != nil || err != errUnavailable {
		t.Fatal(result, err)
	}
}
