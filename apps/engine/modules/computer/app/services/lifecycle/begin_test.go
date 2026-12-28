//go:build darwin || linux

package lifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
	markers "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
)

func beginOf(s *Service, ctx context.Context, cmd BeginCommand, start func(context.Context) error) error {
	cmd.Start = start
	_, err := s.Begin(ctx, cmd)
	return err
}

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
	if err := beginOf(lifetime, ctx, BeginCommand{}, start); err != nil || !unconfirmed() {
		t.Fatal("an ordinary start passed the Stop", err)
	}
	held := func(context.Context) error {
		if _, err := lifetime.Join(ctx, JoinCommand{Digest: a}); !errors.Is(err, domain.ErrMember) {
			t.Fatal("a member was not kept out of the start", err)
		}
		return errDisk
	}
	if err := beginOf(lifetime, ctx, BeginCommand{Fresh: true}, held); !errors.Is(err, errDisk) || !unconfirmed() {
		t.Fatal("a failed start passed the Stop", err)
	}
	if err := beginOf(lifetime, ctx, BeginCommand{Fresh: true}, start); err != nil || unconfirmed() {
		t.Fatal("a fresh start left the Stop unconfirmed", err)
	}
	// A launch without a state directory has no root to pass anything in.
	if err := beginOf(nil, ctx, BeginCommand{Fresh: true, Drained: true}, start); err != nil || started != 3 {
		t.Fatal(started, err)
	}
	if err := beginOf(nil, ctx, BeginCommand{}, func(context.Context) error { return errDisk }); !errors.Is(err, errDisk) {
		t.Fatal(err)
	}
}

// The successor of a run whose drain its start has proven is past that run's
// Stop. One that failed to start, or that finds a member alive, is not.
func TestTheSuccessorOfADrainedRunPassesItsStop(t *testing.T) {
	earlier, _, root := fixture(t)
	if err := prepare(earlier, a); err != nil {
		t.Fatal(err)
	}
	member := join(t, earlier, a)
	stop(t, earlier)
	lifetime, _, _ := at(t, root)
	expected := func(name string, started error, unconfirmed bool) {
		t.Helper()
		if err := beginOf(lifetime, ctx, BeginCommand{Drained: true}, func(context.Context) error { return started }); !errors.Is(err, started) {
			t.Fatal(name, err)
		}
		if now := observe(t, lifetime); now.Unconfirmed != unconfirmed {
			t.Fatal(name, now)
		}
	}
	expected("a member lives", nil, true)
	if _, err := earlier.Leave(ctx, LeaveCommand{Member: member}); err != nil {
		t.Fatal(err)
	}
	expected("the drain was not proven", errDisk, true)
	expected("the drain was proven", nil, false)
	// What is stopped from here on is this run's to confirm.
	stop(t, lifetime)
	expected("a Stop of this run", nil, true)
}

// A closed-lifetime claim excludes a fresh core before its admission callback.
// This uses the real lifecycle repository and service, with a private root.
func TestFreshBeginWaitsForClosedLifetimeClaim(t *testing.T) {
	lifetime, _, root := fixture(t)
	repo, err := markers.New(root)
	if err != nil {
		t.Fatal(err)
	}
	// ClaimClosed only accepts an existing lifetime; establish it through the
	// repository just as an earlier owner would, then release that owner.
	previous, err := repo.Lock(context.Background(), false, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := previous.Release(); err != nil {
		t.Fatal(err)
	}
	claim, err := repo.ClaimClosed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = claim.Release() })
	called := 0
	admit := func(context.Context) error { called++; return nil }
	deadline, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := beginOf(lifetime, deadline, BeginCommand{Fresh: true}, admit); err == nil {
		t.Fatal("fresh begin succeeded while closed lifetime was claimed")
	}
	if called != 0 {
		t.Fatal("admission ran while closed lifetime was claimed", called)
	}
	if err := claim.Check(); err != nil {
		t.Fatal("begin disturbed the closed claim", err)
	}
	if err := claim.Release(); err != nil {
		t.Fatal(err)
	}
	if err := beginOf(lifetime, context.Background(), BeginCommand{Fresh: true}, admit); err != nil {
		t.Fatal("fresh begin after claim release", err)
	}
	if called != 1 {
		t.Fatal("admission did not run exactly once after release", called)
	}
}
