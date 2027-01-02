//go:build unix

package tunnel

import (
	"bufio"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/argument"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/place"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/process"
)

func expect(t *testing.T, result *clientport.TunnelStarted, err error, outcome clientport.StartStatus, code string) {
	t.Helper()
	must(t, err)
	if result == nil || result.Outcome != outcome || result.Code != code || len(result.RuntimeGeneration) != 64 ||
		(result.HealthURL == "") != (outcome != clientport.TunnelReady) {
		t.Fatalf("start: %+v", result)
	}
}

func TestStartRunsTheClientInTheAnchorGroupAndBecomesReady(t *testing.T) {
	for _, mode := range []string{"ready", "slow", "flood"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, mode)
			result, err := h.run()
			expect(t, result, err, clientport.TunnelReady, "")
			if result.HealthURL+"\n" != h.read("endpoint") {
				t.Fatalf("endpoint %q", result.HealthURL)
			}
			pid, ok := h.pid("client.pid")
			if !ok {
				t.Fatal("no client")
			}
			group, err := syscall.Getpgid(pid)
			must(t, err)
			if group != h.group() || group == syscall.Getpgrp() || group == pid {
				t.Fatalf("client %d in group %d, anchor %d", pid, group, h.group())
			}
			state := h.supervisor.State()
			if !state.Running || state.Unresolved || state.Exit != nil || state.RuntimeGeneration != result.RuntimeGeneration {
				t.Fatalf("state: %+v", state)
			}
			info, err := os.Stat(place.HealthURLFile(h.root))
			must(t, err)
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("health file mode %v", info.Mode())
			}
			must(t, h.supervisor.Stop())
			if !gone(-group) || h.supervisor.State() != (tunnel.State{}) {
				t.Fatalf("after stop: %+v", h.supervisor.State())
			}
		})
	}
}

func TestStartGivesTheClientTheClosedCommand(t *testing.T) {
	t.Setenv("FAROL_TUNNEL_LEAK", "leaked")
	h := newHarness(t, "ready")
	h.ready()
	want := argument.RunArguments(place.ProfileRoot(h.root), place.HealthURLFile(h.root), place.PidFile(h.root))
	if got := strings.Split(strings.TrimSuffix(h.read("arguments"), "\n"), "\n"); !slices.Equal(got, want) {
		t.Fatalf("arguments %q", got)
	}
	environment := strings.Split(strings.TrimSuffix(h.read("environment"), "\n"), "\n")
	closed := h.supervisor.command(h.start.Executable.Path, nil, 0).Environment
	for _, entry := range closed {
		if !slices.Contains(environment, entry) {
			t.Errorf("missing %q", entry)
		}
	}
	// The shell of the fake client adds its own bookkeeping.
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if !slices.Contains(closed, entry) && !slices.Contains([]string{"PWD", "OLDPWD", "SHLVL", "_"}, name) {
			t.Errorf("inherited %q", entry)
		}
	}
}

// locked says whether another process holds the client's lock.
func (h *harness) locked() bool {
	h.t.Helper()
	lock, err := place.TryLock(place.LockFile(h.root))
	must(h.t, err)
	if lock != nil {
		must(h.t, lock.Close())
	}
	return lock == nil
}

// waiting closes at the supervisor's first wait.
func (h *harness) waiting() <-chan struct{} {
	entered := make(chan struct{})
	after, once := h.supervisor.system.after, sync.OnceFunc(func() { close(entered) })
	h.supervisor.system.after = func(d time.Duration) <-chan time.Time {
		once()
		return after(d)
	}
	return entered
}

// killOwner runs the tunnel in a backend of its own, kills that backend with
// KILL and gives the client it leaves, whose anchor has not heard of it yet.
func (h *harness) killOwner() int {
	h.t.Helper()
	self, err := os.Executable()
	must(h.t, err)
	owner := exec.Command(self, ownerMode, h.root, h.start.Executable.Path)
	_, err = owner.StdinPipe()
	must(h.t, err)
	output, err := owner.StdoutPipe()
	must(h.t, err)
	must(h.t, owner.Start())
	// Whatever is left of that backend's tunnel ends with the mode file.
	h.t.Cleanup(func() { _ = os.Remove(filepath.Join(h.root, "mode")) })
	line, err := bufio.NewReader(output).ReadString('\n')
	_ = owner.Process.Kill()
	_ = owner.Wait()
	pid, ok := h.pid("client.pid")
	if err != nil || line != "ready\n" || !ok {
		h.t.Fatalf("owner: %q %v", line, err)
	}
	return pid
}

// Only the client holds the lock: the backend closes its own copy.
func TestTheRunningClientAloneHoldsTheLock(t *testing.T) {
	h := newHarness(t, "ready")
	h.ready()
	if !h.locked() {
		t.Fatal("the client holds no lock")
	}
	must(t, h.supervisor.Stop())
	if h.locked() {
		t.Fatal("the lock outlived the client")
	}
}

// A killed backend lets its own locks go at once, and its anchor ends the client
// only after that. The next start waits that out.
func TestStartWaitsForTheClientOfAKilledBackend(t *testing.T) {
	h := newHarness(t, "ready")
	left := h.killOwner()
	if gone(left) || !h.locked() {
		t.Fatal("the lock is not held by the client that is left")
	}
	waiting := h.waiting()
	var result *clientport.TunnelStarted
	var err error
	started := later(func() error {
		result, err = h.run()
		return err
	})
	select {
	case <-waiting:
	case <-started:
		t.Fatalf("the start did not wait: %+v %v", result, err)
	}
	if h.spawned() != 0 {
		t.Fatal("a second client beside the first")
	}
	h.write("release", "")
	expect(t, result, within(t, "start", started), clientport.TunnelReady, "")
	if !eventually(func() bool { return gone(left) }) || h.spawned() != 1 {
		t.Fatalf("first client remains, %d spawns", h.spawned())
	}
}

// With its anchor lost too, nothing ends the client: it keeps the lock, and no
// second client joins it.
func TestStartNeverJoinsAClientThatDoesNotEnd(t *testing.T) {
	h := newHarness(t, "ready")
	left := h.killOwner()
	anchor, err := syscall.Getpgid(left)
	must(t, err)
	must(t, syscall.Kill(anchor, syscall.SIGKILL))
	h.supervisor.limits.held = 200 * time.Millisecond
	result, err := h.run()
	if result != nil || !errors.Is(err, errClientHeld) || failure.Of(err) != failure.Unknown {
		t.Fatalf("start: %+v %v", result, err)
	}
	if h.spawned() != 0 || gone(left) || h.supervisor.State() != (tunnel.State{}) {
		t.Fatalf("state: %+v, %d spawns", h.supervisor.State(), h.spawned())
	}
	if err := h.supervisor.Left(context.Background()); !errors.Is(err, errClientHeld) {
		t.Fatalf("the client that is left is not seen: %v", err)
	}
	// No Stop is confirmed while that client lives, none signals it and none is
	// final.
	for range 2 {
		if err := h.supervisor.Stop(); !errors.Is(err, errClientHeld) || failure.Of(err) != failure.Unknown {
			t.Fatalf("stop beside the client: %v", err)
		}
		if gone(left) || h.supervisor.State() != (tunnel.State{}) {
			t.Fatalf("state: %+v", h.supervisor.State())
		}
	}
	// The end of that client is what admits the next Stop and the next start.
	must(t, os.Remove(filepath.Join(h.root, "mode")))
	if !eventually(func() bool { return gone(left) && !h.locked() }) {
		t.Fatal("the lock outlived the client")
	}
	// The question takes the lock and lets it go.
	for range 2 {
		must(t, h.supervisor.Left(context.Background()))
	}
	must(t, h.supervisor.Stop())
	if h.supervisor.State() != (tunnel.State{}) {
		t.Fatalf("state: %+v", h.supervisor.State())
	}
	h.write("mode", "ready")
	h.ready()
}

// A start that waits for the lock is withdrawn like any other preparation.
func TestAStartThatWaitsForTheLockIsWithdrawn(t *testing.T) {
	for name, withdraw := range map[string]func(*harness, *atomic.Bool){
		// The lock is still held: the start is withdrawn, the Stop unconfirmed.
		"by a Stop": func(h *harness, _ *atomic.Bool) {
			if err := h.supervisor.Stop(); !errors.Is(err, errClientHeld) {
				h.t.Fatal(err)
			}
		},
		"by the caller":             func(_ *harness, refused *atomic.Bool) { refused.Store(true) },
		"by the start's withdrawal": func(_ *harness, refused *atomic.Bool) { refused.Store(true) },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "ready")
			must(t, place.EnsureRoots(h.root))
			held, err := place.TryLock(place.LockFile(h.root))
			must(t, err)
			defer held.Close()
			var refused atomic.Bool
			question := func(context.Context) error {
				if refused.Load() {
					return errors.New("no")
				}
				return nil
			}
			if name == "by the start's withdrawal" {
				h.start.Wait = question
			} else {
				h.start.Check = question
			}
			h.supervisor.limits.held = 15 * time.Second
			waiting := h.waiting()
			started := later(func() error {
				_, err := h.run()
				return err
			})
			<-waiting
			withdraw(h, &refused)
			if err := within(t, "start", started); !errors.Is(err, errWithdrawn) || h.spawned() != 0 {
				t.Fatalf("start: %v, %d spawns", err, h.spawned())
			}
		})
	}
}

// What the client runs from is checked after the wait, right before the spawn,
// and a start that hands the lock to no client lets it go.
func TestTheResourcesAreCheckedAfterTheWaitForTheLock(t *testing.T) {
	for name, change := range map[string]func(*harness) func(*clientport.TunnelStarted, error){
		"a replaced executable": func(h *harness) func(*clientport.TunnelStarted, error) {
			must(h.t, os.WriteFile(h.start.Executable.Path, []byte("#!/bin/sh\nexit 0\n"), 0o700))
			return func(result *clientport.TunnelStarted, err error) {
				if result != nil || !errors.Is(err, executable.ErrSelectionStale) {
					h.t.Fatalf("start: %+v %v", result, err)
				}
			}
		},
		"changed resources": func(h *harness) func(*clientport.TunnelStarted, error) {
			h.changed.Store(true)
			return func(result *clientport.TunnelStarted, err error) {
				expect(h.t, result, err, clientport.TunnelUnreachable, clientport.TunnelStartFailed)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "ready")
			must(t, place.EnsureRoots(h.root))
			held, err := place.TryLock(place.LockFile(h.root))
			must(t, err)
			defer held.Close()
			h.start.Recheck = func(context.Context) error {
				if h.changed.Load() {
					return errors.New("changed")
				}
				return nil
			}
			waiting := h.waiting()
			var result *clientport.TunnelStarted
			started := later(func() error {
				result, err = h.run()
				return nil
			})
			<-waiting
			answered := change(h)
			must(t, held.Close())
			must(t, within(t, "start", started))
			answered(result, err)
			if h.spawned() != 0 || h.locked() {
				t.Fatalf("%d spawns, locked %t", h.spawned(), h.locked())
			}
		})
	}
}

// A second tunnel is never started while the first is owned.
func TestStartRefusesWhileATunnelIsOwned(t *testing.T) {
	h := newHarness(t, "ready")
	h.ready()
	if _, err := h.run(); !errors.Is(err, errAlreadyRunning) || h.spawned() != 1 {
		t.Fatalf("second start: %v, %d spawns", err, h.spawned())
	}
	must(t, h.supervisor.Stop())
	h.ready()
}

// The client that ends before readiness takes its group with it.
func TestStartReportsAnEarlyExitAfterEndingTheGroup(t *testing.T) {
	h := newHarness(t, "exit")
	h.supervisor.config.Readiness = 30 * time.Second
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelExitedEarly)
	if !gone(-h.group()) || h.supervisor.State() != (tunnel.State{}) {
		t.Fatalf("group or state remains: %+v", h.supervisor.State())
	}
	h.write("mode", "ready")
	h.ready()
}

func TestStartEndsTheGroupWhenNoHealthIsPublished(t *testing.T) {
	h := newHarness(t, "silent")
	h.supervisor.config.Readiness = 200 * time.Millisecond
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelReadinessTimeout)
	if !gone(-h.group()) || h.supervisor.State().Running {
		t.Fatal("group remains")
	}
}

// A client that published its health but is never ready may be at work: the
// outcome is unknown, it keeps running and only its proven end admits a start.
func TestStartLeavesAPublishedUnreadyTunnelRunning(t *testing.T) {
	h := newHarness(t, "ready")
	h.status.Store(http.StatusServiceUnavailable)
	// The readiness time passes as soon as the endpoint has refused once.
	h.supervisor.system.now = func() time.Time {
		if h.probed.Load() > 0 {
			return time.Now().Add(time.Hour)
		}
		return time.Now()
	}
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnknown, clientport.TunnelReadinessTimeout)
	if gone(-h.group()) || !h.supervisor.State().Running || h.probed.Load() == 0 {
		t.Fatalf("state: %+v", h.supervisor.State())
	}
	if h.supervisor.Ready(context.Background()) {
		t.Fatal("an unready start published its endpoint")
	}
	if _, err := h.run(); !errors.Is(err, errAlreadyRunning) || h.spawned() != 1 {
		t.Fatalf("second start: %v", err)
	}
	must(t, h.supervisor.Stop())
	h.status.Store(http.StatusOK)
	h.ready()
}

func TestStartEndsTheGroupOnAnUnsafeHealthFile(t *testing.T) {
	h := newHarness(t, "unsafe")
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelStartFailed)
	if !gone(-h.group()) || h.supervisor.State().Running {
		t.Fatal("group remains")
	}
}

// The anchor cannot run the client: with the group proven gone the start is
// unreachable, and the code still says that the client was not observed.
func TestStartReportsAnUnrunnableClientAsUnreachable(t *testing.T) {
	h := newHarness(t, "ready")
	must(t, os.WriteFile(h.start.Executable.Path, []byte("#!/nonexistent\n"), 0o700))
	h.start.Executable.SHA256 = digestOf(t, h.start.Executable.Path)
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelUnobserved)
	if !gone(-h.group()) || h.supervisor.State() != (tunnel.State{}) {
		t.Fatalf("group or state remains: %+v", h.supervisor.State())
	}
}

// An anchor lost before readiness: only the proof that its group ended makes
// the start unreachable and releases the run.
func TestStartAfterALostAnchorFollowsTheProofOfTheGroupsEnd(t *testing.T) {
	for name, proven := range map[string]bool{
		"gone":         true,
		"inconclusive": false,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "silent")
			h.supervisor.config.Readiness = 30 * time.Second
			h.supervisor.limits.kill = 200 * time.Millisecond
			var blind atomic.Bool
			blind.Store(!proven)
			h.supervisor.system.signal = func(pid int, signal syscall.Signal) error {
				if signal == 0 && blind.Load() {
					return syscall.EPERM
				}
				return syscall.Kill(pid, signal)
			}
			var result *clientport.TunnelStarted
			var err error
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				result, err = h.run()
			}()
			if !eventually(func() bool { _, ok := h.pid("client.pid"); return ok }) {
				t.Fatal("no client")
			}
			h.write("lose-anchor", "")
			<-finished
			if proven {
				expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelUnobserved)
				if h.supervisor.State() != (tunnel.State{}) {
					t.Fatalf("state: %+v", h.supervisor.State())
				}
				return
			}
			expect(t, result, err, clientport.TunnelUnknown, clientport.TunnelUnobserved)
			if state := h.supervisor.State(); !state.Running || state.Exit == nil || state.Exit.Exited {
				t.Fatalf("an unproven end released the tunnel: %+v", state)
			}
			blind.Store(false)
			must(t, h.supervisor.Stop())
		})
	}
}

// Without the proof that the group ended, nothing is reported unreachable and
// no other start is admitted.
func TestStartReportsAnUnprovenEndAsUnknown(t *testing.T) {
	h := newHarness(t, "unsafe")
	h.supervisor.limits.kill = 200 * time.Millisecond
	var blind atomic.Bool
	blind.Store(true)
	h.supervisor.system.signal = func(pid int, signal syscall.Signal) error {
		if signal == 0 && blind.Load() {
			return syscall.EPERM
		}
		return syscall.Kill(pid, signal)
	}
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnknown, clientport.TunnelStartFailed)
	if !h.supervisor.State().Running {
		t.Fatal("an unproven end released the tunnel")
	}
	if _, err := h.run(); !errors.Is(err, errAlreadyRunning) || h.spawned() != 1 {
		t.Fatalf("second start: %v", err)
	}
	if err := h.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) {
		t.Fatalf("stop: %v", err)
	}
	// The unknown Stop is final; the owner's own close still ends the group.
	blind.Store(false)
	if err := h.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) || !h.supervisor.State().Unresolved {
		t.Fatalf("later stop: %v", err)
	}
	must(t, h.supervisor.Shutdown())
}

// The Stop answers a start that it ends: confirmed, the client exited before
// it was ready. Without the proof the start stays unknown.
func TestAStartEndedByAStopIsUnknownOnlyWithoutItsProof(t *testing.T) {
	for _, proven := range []bool{true, false} {
		h := newHarness(t, "ready")
		h.status.Store(http.StatusServiceUnavailable)
		h.supervisor.limits.kill = 200 * time.Millisecond
		var blind, asked atomic.Bool
		blind.Store(!proven)
		h.supervisor.system.signal = func(pid int, signal syscall.Signal) error {
			if signal == 0 && blind.Load() {
				return syscall.EPERM
			}
			return syscall.Kill(pid, signal)
		}
		h.start.Check = func(context.Context) error {
			if asked.Load() {
				return clientport.ErrStopAsked
			}
			return nil
		}
		stop := make(chan struct{})
		stopped := make(chan error, 1)
		go func() {
			<-stop
			stopped <- h.supervisor.Stop()
		}()
		real := h.supervisor.system.ready
		h.supervisor.system.ready = func(probe context.Context, url string) bool {
			if asked.CompareAndSwap(false, true) {
				// The Stop runs only after the start has seen it asked.
				time.AfterFunc(50*time.Millisecond, func() { close(stop) })
			}
			return real(probe, url)
		}
		result, err := h.run()
		if proven {
			expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelExitedEarly)
			must(t, <-stopped)
			continue
		}
		if result != nil || !errors.Is(err, errInterrupted) || !errors.Is(<-stopped, errStopUnconfirmed) {
			t.Fatalf("start: %+v %v", result, err)
		}
		blind.Store(false)
		must(t, h.supervisor.Shutdown())
	}
}

// A start whose own outcome is unknown latches for the life of the supervisor.
func TestStartNeverRepeatsAfterAnUnknownSpawn(t *testing.T) {
	h := newHarness(t, "ready")
	attempts := 0
	real := h.supervisor.system.spawn
	h.supervisor.system.spawn = func([]string, process.Command) (*process.Process, error) {
		attempts++
		return nil, errors.New("the acknowledgement was lost")
	}
	first, err := h.run()
	expect(t, first, err, clientport.TunnelUnknown, clientport.TunnelStartFailed)
	h.supervisor.system.spawn = real
	// The original identity, even for another and even for an invalid input.
	h.start.ConnectorGeneration = 0
	again, err := h.run()
	must(t, err)
	if *again != *first || attempts != 1 || h.spawned() != 0 {
		t.Fatalf("second start: %+v after %+v, %d spawns", again, first, h.spawned())
	}
	state := h.supervisor.State()
	if !state.Running || !state.Unresolved {
		t.Fatalf("state: %+v", state)
	}
	if err := h.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) || failure.Of(err) != failure.Unknown {
		t.Fatalf("stop: %v", err)
	}
}

func TestStartReportsAKnownSpawnFailureAsUnreachable(t *testing.T) {
	h := newHarness(t, "ready")
	h.supervisor.config.Anchor = []string{filepath.Join(h.root, "no-such-anchor")}
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelStartFailed)
	if h.supervisor.State() != (tunnel.State{}) {
		t.Fatalf("state: %+v", h.supervisor.State())
	}
}

func TestStartRefusesBeforeAnyProcess(t *testing.T) {
	h := newHarness(t, "ready")
	valid := h.start
	refused := func(want error) {
		t.Helper()
		if _, err := h.run(); !errors.Is(err, want) || failure.Of(err) != failure.Refused || h.spawned() != 0 {
			t.Fatalf("%v: %v", want, err)
		}
		h.start = valid
	}
	h.start.Executable.Path = "tunnel-client"
	refused(errExecutableInvalid)
	for _, change := range []func(){
		func() { h.start.Executable.SHA256 = strings.Repeat("A", 64) },
		func() { h.start.ConnectorGeneration = 0 },
		func() { h.start.ComputerGeneration = 0 },
		func() { h.start.BuildID = "b" },
		func() { h.start.LaunchContractSHA256 = strings.Repeat("c", 65) },
	} {
		change()
		refused(errStartInput)
	}
	h.start.Check = func(context.Context) error { return errors.New("closed") }
	refused(errWithdrawn)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.supervisor.Start(cancelled, h.start); !errors.Is(err, errWithdrawn) {
		t.Fatal(err)
	}
	must(t, os.MkdirAll(filepath.Dir(place.HealthURLFile(h.root)), 0o700))
	must(t, os.Symlink("elsewhere", place.PidFile(h.root)))
	if _, err := h.run(); err == nil || err.Error() != "CONNECTOR_RUNTIME_UNSAFE" || failure.Of(err) != failure.Refused || h.spawned() != 0 {
		t.Fatalf("a planted pid file: %v", err)
	}
	h.start = valid
}

// A file that is not the selected bytes is never run.
func TestStartRunsOnlyTheSelectedExecutable(t *testing.T) {
	h := newHarness(t, "ready")
	must(t, os.WriteFile(h.start.Executable.Path, []byte("#!/bin/sh\nexit 0\n"), 0o700))
	if _, err := h.run(); !errors.Is(err, executable.ErrSelectionStale) || h.spawned() != 0 {
		t.Fatalf("changed bytes: %v, %d spawns", err, h.spawned())
	}
	h.start.Executable.SHA256 = digestOf(t, h.start.Executable.Path)
	must(t, os.Chmod(h.start.Executable.Path, 0o722))
	if _, err := h.run(); err == nil || err.Error() != unsafeExecutable || failure.Of(err) != failure.Refused || h.spawned() != 0 {
		t.Fatalf("writable file: %v", err)
	}
}

// Withdrawn resources or admission at the last step start nothing.
func TestStartIsUnreachableWhenWithdrawnAtDispatch(t *testing.T) {
	h := newHarness(t, "ready")
	h.start.Recheck = func(context.Context) error { return errors.New("changed") }
	result, err := h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelStartFailed)

	// A read that the start's own withdrawal ended is that withdrawal.
	withdrew := false
	h.start.Recheck = func(context.Context) error { withdrew = true; return errors.New("ended") }
	h.start.Wait = func(context.Context) error {
		if withdrew {
			return errors.New("withdrawn")
		}
		return nil
	}
	_, err = h.run()
	refusal(t, "withdrawn during the read", err, withdrawn)

	h.start.Recheck, h.start.Wait = nil, nil
	checks := 0
	h.start.Check = func(context.Context) error {
		if checks++; checks == 3 {
			return errors.New("closed")
		}
		return nil
	}
	result, err = h.run()
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelStartFailed)
	if h.spawned() != 0 {
		t.Fatal("spawned after withdrawal")
	}
}

// A readiness request has only what remains of the readiness time, and an
// answer that arrives after it is a timeout: never a ready tunnel, and not the
// caller's withdrawal. The clock stands still until the request has used it up.
func TestStartNeverTakesAReadinessAnswerAfterItsBudget(t *testing.T) {
	for name, late := range map[string]bool{
		"success": true,
		"failure": false,
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, "ready")
			h.supervisor.config.Readiness = 100 * time.Millisecond
			frozen := time.Now()
			var passed atomic.Int64
			h.supervisor.system.now = func() time.Time { return frozen.Add(time.Duration(passed.Load())) }
			var allowed time.Duration
			h.supervisor.system.ready = func(ctx context.Context, _ string) bool {
				started := time.Now()
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
				allowed = time.Since(started)
				passed.Store(int64(101 * time.Millisecond))
				return late
			}
			result, err := h.run()
			expect(t, result, err, clientport.TunnelUnknown, clientport.TunnelReadinessTimeout)
			if allowed > 3*time.Second {
				t.Fatalf("the request was not bounded by the budget: %v", allowed)
			}
			if h.supervisor.Ready(context.Background()) || !h.supervisor.State().Running {
				t.Fatalf("state: %+v", h.supervisor.State())
			}
		})
	}
}

// Cancellation ends the wait, not the tunnel, and is not a clean refusal.
func TestStartInterruptedWhileWaitingLeavesTheTunnelForStop(t *testing.T) {
	h := newHarness(t, "ready")
	h.status.Store(http.StatusServiceUnavailable)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	real := h.supervisor.system.ready
	h.supervisor.system.ready = func(probe context.Context, url string) bool {
		cancel()
		return real(probe, url)
	}
	result, err := h.supervisor.Start(ctx, h.start)
	if result != nil || !errors.Is(err, errInterrupted) || failure.Of(err) != failure.Unknown || err.Error() != withdrawn {
		t.Fatalf("start: %+v %v", result, err)
	}
	if gone(-h.group()) || !h.supervisor.State().Running {
		t.Fatal("cancellation ended the tunnel")
	}
	must(t, h.supervisor.Stop())
}

func TestStartIsSupersededByStop(t *testing.T) {
	h := newHarness(t, "silent")
	finished := make(chan struct{})
	var result *clientport.TunnelStarted
	var err error
	go func() {
		defer close(finished)
		result, err = h.run()
	}()
	if !eventually(func() bool { _, ok := h.pid("client.pid"); return ok }) {
		t.Fatal("no client")
	}
	must(t, h.supervisor.Stop())
	<-finished
	expect(t, result, err, clientport.TunnelUnreachable, clientport.TunnelExitedEarly)
}

func TestDeriveGenerationSeparatesItsParts(t *testing.T) {
	start := clientport.TunnelStart{
		ConnectorGeneration: 1,
		ComputerGeneration:  23,
	}
	other := clientport.TunnelStart{
		ConnectorGeneration: 12,
		ComputerGeneration:  3,
	}
	if deriveGeneration("n", start) == deriveGeneration("n", other) {
		t.Fatal("parts run together")
	}
}

func TestGenerationMatchesTypeScript(t *testing.T) {
	var rows struct {
		Generation []struct {
			Nonce                string
			ExecutableSha256     string
			BuildID              string
			LaunchContractSha256 string
			Generation           string
			ConnectorGeneration  uint64
			ComputerGeneration   uint64
		}
	}
	golden(t, "tunnel-command.json", &rows)
	if len(rows.Generation) == 0 {
		t.Fatal("no rows")
	}
	for _, row := range rows.Generation {
		got := deriveGeneration(row.Nonce, clientport.TunnelStart{
			Executable:           tunnel.Executable{SHA256: row.ExecutableSha256},
			ConnectorGeneration:  row.ConnectorGeneration,
			ComputerGeneration:   row.ComputerGeneration,
			BuildID:              row.BuildID,
			LaunchContractSHA256: row.LaunchContractSha256,
		})
		if got != row.Generation {
			t.Errorf("%+v: %s", row, got)
		}
	}
}
