//go:build unix

package tunnel

import (
	"context"
	"errors"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

const (
	busy         = "CONNECTOR_ALREADY_RUNNING"
	unconfigured = "CONNECTOR_CONFIGURE_OUTCOME_UNKNOWN"
)

// refusal requires a refusal with code: nothing was attempted.
func refusal(t *testing.T, what string, err error, code string) {
	t.Helper()
	if failure.Of(err) != failure.Refused || err == nil || err.Error() != code {
		t.Errorf("%s: %v, want the refusal %s", what, err, code)
	}
}

func (h *harness) refused(code string) {
	h.t.Helper()
	result, err := h.run()
	if result != nil {
		h.t.Errorf("start: %+v, want the refusal %s", result, code)
		return
	}
	refusal(h.t, "start", err, code)
}

// holdFirst is a step whose first call waits until released, whatever its
// context says.
func holdFirst() (step func(context.Context) error, entered <-chan struct{}, release func()) {
	inside, gate := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	return func(context.Context) error {
		if first.CompareAndSwap(false, true) {
			close(inside)
			<-gate
		}
		return nil
	}, inside, sync.OnceFunc(func() { close(gate) })
}

// later runs call aside and hands over what it answered.
func later(call func() error) <-chan error {
	done := make(chan error, 1)
	go func() { done <- call() }()
	return done
}

func within(t *testing.T, what string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not return", what)
		return nil
	}
}

func TestStartIsRefusedAfterAnUnknownConfiguration(t *testing.T) {
	h := newHarness(t, "ready")
	h.write("command", "fail")
	if err := h.supervisor.Configure(context.Background(), h.configuration()); !errors.Is(err, errConfigureUnknown) {
		t.Fatal(err)
	}
	h.refused(unconfigured)
	if state := h.supervisor.State(); h.spawned() != 0 || state.Running || !state.Unresolved {
		t.Fatalf("%d spawns, state %+v", h.spawned(), state)
	}
}

func TestConfigureIsRefusedWhileATunnelIsOwnedOrUnresolved(t *testing.T) {
	t.Run("owned", func(t *testing.T) {
		h := newHarness(t, "leave")
		configuration := h.configuration()
		h.ready()
		ran := len(h.arguments())
		refusal(t, "running", h.supervisor.Configure(context.Background(), configuration), busy)
		h.write("leave", "")
		if !eventually(func() bool { return gone(-h.group()) }) {
			t.Fatal("group remains")
		}
		refusal(t, "ended, not stopped", h.supervisor.Configure(context.Background(), configuration), busy)
		if len(h.arguments()) != ran || h.supervisor.State().Unresolved {
			t.Fatalf("ran %q", h.arguments())
		}
		must(t, h.supervisor.Stop())
		must(t, h.supervisor.Configure(context.Background(), configuration))
	})
	t.Run("unresolved", func(t *testing.T) {
		h := newHarness(t, "ready")
		h.supervisor.system.spawn = func([]string, process.Command) (*process.Process, error) {
			return nil, errors.New("the acknowledgement was lost")
		}
		first, err := h.run()
		expect(t, first, err, clientport.TunnelUnknown, clientport.TunnelStartFailed)
		refusal(t, "unresolved", h.supervisor.Configure(context.Background(), h.configuration()), busy)
		if h.arguments() != nil {
			t.Fatalf("ran %q", h.arguments())
		}
		// The unresolved identity is still what a start answers.
		again, err := h.run()
		expect(t, again, err, clientport.TunnelUnknown, clientport.TunnelStartFailed)
	})
}

// While a configuration runs, nothing else passes; its unknown outcome is
// recorded before the next one does.
func TestAConfigurationInFlightHoldsTheGate(t *testing.T) {
	h := newHarness(t, "ready")
	configuration := h.configuration()
	hold, entered, release := holdFirst()
	defer release()
	var ran atomic.Int32
	h.supervisor.system.run = func(ctx context.Context, _ process.Command) (bool, error) {
		ran.Add(1)
		_ = hold(ctx)
		return true, errors.New("interrupted")
	}
	first := later(func() error { return h.supervisor.Configure(context.Background(), configuration) })
	<-entered
	h.refused(busy)
	refusal(t, "second configuration", within(t, "second configuration",
		later(func() error { return h.supervisor.Configure(context.Background(), configuration) })), busy)
	release()
	if err := within(t, "configuration", first); !errors.Is(err, errConfigureUnknown) {
		t.Fatal(err)
	}
	h.refused(unconfigured)
	if h.spawned() != 0 || ran.Load() != 1 || h.supervisor.State().Running {
		t.Fatalf("%d spawns, %d commands", h.spawned(), ran.Load())
	}
}

func TestAStartInPreparationHoldsTheGate(t *testing.T) {
	h := newHarness(t, "ready")
	configuration := h.configuration()
	hold, entered, release := holdFirst()
	defer release()
	h.start.Recheck = hold
	first := later(func() error { h.ready(); return nil })
	<-entered
	refusal(t, "configuration", within(t, "configuration",
		later(func() error { return h.supervisor.Configure(context.Background(), configuration) })), busy)
	refusal(t, "second start", within(t, "second start", later(func() error {
		_, err := h.supervisor.Start(context.Background(), h.start)
		return err
	})), busy)
	release()
	must(t, within(t, "start", first))
	if h.spawned() != 1 {
		t.Fatalf("%d spawns", h.spawned())
	}
}

// Whoever passes first decides: an unknown configuration and a tunnel never
// exist together, so Stop is never refused while a group runs.
func TestConcurrentStartsAndConfigurationsNeverMix(t *testing.T) {
	for range 5 {
		h := newHarness(t, "ready")
		configuration := h.configuration()
		h.supervisor.system.run = func(context.Context, process.Command) (bool, error) { return true, errors.New("interrupted") }
		var calls sync.WaitGroup
		for range 4 {
			calls.Add(2)
			go func() { defer calls.Done(); _, _ = h.run() }()
			go func() { defer calls.Done(); _ = h.supervisor.Configure(context.Background(), configuration) }()
		}
		calls.Wait()
		state := h.supervisor.State()
		switch spawned := h.spawned(); {
		case spawned == 0 && state.Unresolved:
			h.refused(unconfigured)
		case spawned == 1 && !state.Unresolved:
			must(t, h.supervisor.Stop())
		default:
			t.Fatalf("%d spawns, state %+v", spawned, state)
		}
	}
}

// Stop does not wait behind a preparation, and what it withdrew never spawns.
func TestStopWithdrawsAStartThatIsStillPreparing(t *testing.T) {
	for _, step := range []string{"recheck", "check", "yes"} {
		t.Run(step, func(t *testing.T) {
			h := newHarness(t, "ready")
			hold, entered, release := holdFirst()
			defer release()
			switch step {
			case "recheck":
				h.start.Recheck = hold
			case "check":
				h.start.Check = hold
			default:
				h.start.Confirm = hold
			}
			var result *clientport.TunnelStarted
			started := later(func() (err error) { result, err = h.run(); return err })
			<-entered
			must(t, within(t, "stop", later(h.supervisor.Stop)))
			// The first question comes before the lock is taken.
			if step != "check" && h.locked() {
				t.Fatal("a withdrawn preparation keeps the lock")
			}
			release()
			refusal(t, "withdrawn start", within(t, "start", started), withdrawn)
			if result != nil || h.spawned() != 0 {
				t.Fatalf("%+v, %d spawns", result, h.spawned())
			}
		})
	}
	t.Run("cancelled preparation", func(t *testing.T) {
		h := newHarness(t, "ready")
		entered := make(chan struct{})
		h.start.Recheck = func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			return ctx.Err()
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := later(func() error { _, err := h.supervisor.Start(ctx, h.start); return err })
		<-entered
		must(t, within(t, "stop", later(h.supervisor.Stop)))
		refusal(t, "withdrawn start", within(t, "start", started), withdrawn)
	})
	t.Run("a later start is untouched", func(t *testing.T) {
		h := newHarness(t, "ready")
		hold, entered, release := holdFirst()
		defer release()
		h.start.Recheck = hold
		old := later(func() error { _, err := h.supervisor.Start(context.Background(), h.start); return err })
		<-entered
		must(t, within(t, "stop", later(h.supervisor.Stop)))
		must(t, within(t, "new start", later(func() error { h.ready(); return nil })))
		release()
		refusal(t, "withdrawn start", within(t, "start", old), withdrawn)
		if _, err := os.Stat(place.HealthURLFile(h.root)); err != nil || h.spawned() != 1 || !h.supervisor.Ready(context.Background()) {
			t.Fatalf("the old start touched the new tunnel: %v, %d spawns", err, h.spawned())
		}
	})
}

// A spawn under way is waited for, but only so long.
func TestStopWaitsOnlyABoundedTimeForASpawn(t *testing.T) {
	setup := func(t *testing.T, bound time.Duration) (h *harness, waiting <-chan struct{}, release func(), started <-chan error) {
		h = newHarness(t, "ready")
		h.supervisor.limits.register = bound
		hold, entered, release := holdFirst()
		spawn := h.supervisor.system.spawn
		h.supervisor.system.spawn = func(anchor []string, run process.Command) (*process.Process, error) {
			_ = hold(context.Background())
			return spawn(anchor, run)
		}
		asked := make(chan struct{}, 1)
		h.supervisor.system.after = func(d time.Duration) <-chan time.Time {
			if d == bound {
				asked <- struct{}{}
			}
			return time.After(d)
		}
		started = later(func() error { _, err := h.run(); return err })
		<-entered
		return h, asked, release, started
	}
	t.Run("not settled", func(t *testing.T) {
		h, _, release, started := setup(t, 150*time.Millisecond)
		defer release()
		err := within(t, "stop", later(h.supervisor.Stop))
		if !errors.Is(err, errStopUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Fatal(err)
		}
		release()
		must(t, within(t, "start", started))
		// The unknown Stop is final; only the owner's own close ends the spawn.
		refusal := within(t, "later stop", later(h.supervisor.Stop))
		if !errors.Is(refusal, errStopUnconfirmed) || !h.supervisor.State().Running {
			t.Fatal(refusal)
		}
		must(t, h.supervisor.Shutdown())
	})
	t.Run("settled", func(t *testing.T) {
		h, waiting, release, started := setup(t, time.Minute)
		defer release()
		stopped := later(h.supervisor.Stop)
		select {
		case <-waiting:
		case err := <-stopped:
			t.Fatalf("stop did not wait for the spawn: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("stop is not waiting with its bound")
		}
		release()
		must(t, within(t, "stop", stopped))
		// The start saw its run end or be ready first; either way nothing is left.
		must(t, within(t, "start", started))
		if !gone(-h.group()) || h.supervisor.State() != (tunnel.State{}) {
			t.Fatalf("state: %+v", h.supervisor.State())
		}
	})
}

// The final yes is the last thing asked, after everything Go prepares, and
// without it nothing is written or spawned.
func TestNothingRunsWithoutTheFinalYes(t *testing.T) {
	h := newHarness(t, "ready")
	var asked []string
	note := func(what string, err error) func(context.Context) error {
		return func(context.Context) error {
			asked = append(asked, what)
			return err
		}
	}
	no := errors.New("no")
	h.start.Recheck = note("recheck", nil)
	h.start.Check, h.start.Confirm = note("check", nil), note("yes", no)
	result, err := h.run()
	refusal(t, "start", err, withdrawn)
	if result != nil || h.spawned() != 0 || !slices.Equal(asked, []string{"check", "check", "recheck", "check", "yes"}) {
		t.Fatal(result, h.spawned(), asked)
	}
	asked = nil
	configuration := h.configuration()
	configuration.Check, configuration.Confirm = note("check", nil), note("yes", no)
	refusal(t, "configure", h.supervisor.Configure(context.Background(), configuration), withdrawn)
	if len(h.arguments()) != 0 || h.supervisor.State().Unresolved ||
		!slices.Equal(asked, []string{"check", "check", "yes"}) {
		t.Fatal(h.arguments(), asked)
	}
	asked = nil
	h.start.Confirm = note("yes", nil)
	h.ready()
	yes := slices.Index(asked, "yes")
	if yes < 0 || slices.Contains(asked[yes+1:], "yes") || h.spawned() != 1 {
		t.Fatal(asked, h.spawned())
	}
}
