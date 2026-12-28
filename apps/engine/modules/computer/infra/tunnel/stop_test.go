//go:build unix

package tunnel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestStopEndsAClientThatIgnoresTerm(t *testing.T) {
	h := newHarness(t, "stubborn")
	h.ready()
	must(t, h.supervisor.Stop())
	pid, _ := h.pid("client.pid")
	if !gone(-h.group()) || !eventually(func() bool { return gone(pid) }) {
		t.Fatal("client remains")
	}
	must(t, h.supervisor.Stop())
}

// A client that ends must not leave members of its group alive. The tunnel
// stays owned, with the observation, until Stop.
func TestAnEndedClientTakesItsGroupAndStaysOwnedUntilStop(t *testing.T) {
	for _, mode := range []string{"leave", "grandchild", "orphan"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, mode)
			h.ready()
			grandchild, has := h.pid("grandchild.pid")
			if has != (mode != "leave") || has && gone(grandchild) {
				t.Fatal("unexpected grandchild")
			}
			h.write("leave", "")
			if !eventually(func() bool { return gone(-h.group()) }) {
				t.Fatal("the group outlived its client")
			}
			if has && !eventually(func() bool { return gone(grandchild) }) {
				t.Fatal("grandchild remains")
			}
			state := h.supervisor.State()
			if !state.Running || state.Exit == nil || !state.Exit.Exited || state.Exit.Code == nil || *state.Exit.Code != 7 {
				t.Fatalf("state: %+v", state)
			}
			if _, err := h.run(); !errors.Is(err, errAlreadyRunning) {
				t.Fatalf("start before stop: %v", err)
			}
			must(t, h.supervisor.Stop())
			if h.supervisor.State() != (tunnel.State{}) {
				t.Fatalf("state: %+v", h.supervisor.State())
			}
		})
	}
}

// An anchor lost from outside is not evidence about the group: it is ended
// while the group number is still ours, and only then released.
func TestALostAnchorEndsItsGroupAsUnknown(t *testing.T) {
	h := newHarness(t, "ready")
	h.ready()
	client, _ := h.pid("client.pid")
	h.write("lose-anchor", "")
	if !eventually(func() bool { return gone(-h.group()) && gone(client) }) {
		t.Fatal("the group outlived its anchor")
	}
	if !eventually(func() bool { return !h.supervisor.State().Running }) {
		t.Fatal("a proven end of a lost tunnel is not released")
	}
	if exit := h.supervisor.State().Exit; exit == nil || exit.Exited {
		t.Fatalf("observation: %+v", exit)
	}
	must(t, os.Remove(filepath.Join(h.root, "lose-anchor")))
	h.ready()
}

// scripted answers the host's questions about one group without a process.
type scripted struct {
	supervisor *Supervisor
	run        *run
	ended      chan struct{}
	now        time.Time
	events     []string
	// answers are the replies to signal 0, the last one repeating.
	answers []error
}

func script(t *testing.T, anchorEnds bool, answers ...error) *scripted {
	t.Helper()
	s, err := New(Config{Root: "/r", Home: "/h", Temp: "/t", Anchor: []string{"/a"}})
	must(t, err)
	f := &scripted{supervisor: s, ended: make(chan struct{}), now: time.Unix(1000, 0), answers: answers}
	f.run = &run{process: &process{group: 4321, ended: f.ended, reap: func() tunnel.Exit {
		f.events = append(f.events, "reap")
		return tunnel.Exit{}
	}}}
	s.current = f.run
	s.system.now = func() time.Time { return f.now }
	s.system.after = func(d time.Duration) <-chan time.Time {
		if d != s.limits.probe {
			f.events = append(f.events, "wait "+d.String())
		}
		f.now = f.now.Add(d)
		elapsed := make(chan time.Time, 1)
		elapsed <- f.now
		return elapsed
	}
	s.system.signal = func(pid int, signal syscall.Signal) error {
		if pid != -4321 {
			t.Errorf("signalled %d", pid)
		}
		if signal != 0 {
			f.events = append(f.events, signalName(signal))
			if signal == syscall.SIGKILL && anchorEnds {
				close(f.ended)
				anchorEnds = false
			}
			return nil
		}
		answer := f.answers[0]
		if len(f.answers) > 1 {
			f.answers = f.answers[1:]
		}
		f.events = append(f.events, fmt.Sprint("ask ", answer))
		return answer
	}
	return f
}

func signalName(signal syscall.Signal) string {
	if signal == syscall.SIGTERM {
		return "TERM"
	}
	return "KILL"
}

func (f *scripted) signals() []string {
	return slices.DeleteFunc(slices.Clone(f.events), func(event string) bool { return event != "TERM" && event != "KILL" })
}

func TestStopSendsTermThenKillAndAsksUntilTheGroupIsGone(t *testing.T) {
	f := script(t, true, syscall.EPERM, nil, syscall.ESRCH)
	must(t, f.supervisor.Stop())
	want := []string{"TERM", "wait 500ms", "KILL", "reap",
		"ask " + syscall.EPERM.Error(), "ask <nil>", "ask " + syscall.ESRCH.Error()}
	if !slices.Equal(f.events, want) {
		t.Fatalf("events %q", f.events)
	}
	if f.supervisor.current != nil {
		t.Fatal("not released")
	}
	// The owner's close after it, however often, touches nothing.
	f.events = nil
	must(t, f.supervisor.Shutdown())
	must(t, f.supervisor.Shutdown())
	if len(f.events) != 0 {
		t.Fatalf("events %q", f.events)
	}
}

// EPERM and success both mean that members remain; neither is an end.
func TestStopNeverReadsARefusedOrAnsweredGroupAsGone(t *testing.T) {
	for _, answer := range []error{syscall.EPERM, nil, syscall.EINVAL} {
		f := script(t, true, answer)
		start := f.now
		if err := f.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) {
			t.Fatalf("%v: %v", answer, err)
		}
		if f.supervisor.current != f.run || !f.supervisor.State().Running {
			t.Fatalf("%v: released", answer)
		}
		if asked := f.now.Sub(start); asked < 1500*time.Millisecond || asked > 1600*time.Millisecond {
			t.Fatalf("%v: asked for %v", answer, asked)
		}
	}
}

// Once the anchor is collected the group number may be another's: a retry only
// asks.
func TestStopNeverSignalsWithoutItsAnchor(t *testing.T) {
	f := script(t, true, nil)
	if err := f.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) {
		t.Fatal(err)
	}
	if got := f.signals(); !slices.Equal(got, []string{"TERM", "KILL"}) {
		t.Fatalf("signals %q", got)
	}
	// Only the owner's own close asks again; a later Stop is not even a question.
	f.events, f.answers = nil, []error{syscall.ESRCH}
	if err := f.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) || len(f.events) != 0 {
		t.Fatal(err, f.events)
	}
	must(t, f.supervisor.Shutdown())
	if got := f.signals(); len(got) != 0 || slices.Contains(f.events, "reap") {
		t.Fatalf("events %q", f.events)
	}
}

// A Stop that ended unknown is final: one round of signals, and no later public
// Stop, configuration or start does anything. The anchor is still ours, so the
// owner's own close tries again.
func TestStopKeepsTheAnchorItCouldNotEnd(t *testing.T) {
	f := script(t, false, syscall.ESRCH)
	round := []string{"TERM", "wait 500ms", "KILL", "wait 1s"}
	if err := f.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) || !slices.Equal(f.events, round) {
		t.Fatal(err, f.events)
	}
	f.events = nil
	if err := f.supervisor.Stop(); !errors.Is(err, errStopUnconfirmed) {
		t.Fatal(err)
	}
	refusal(t, "configure", f.supervisor.Configure(context.Background(), client.TunnelConfiguration{}), errStopUnconfirmed.Code())
	_, err := f.supervisor.Start(context.Background(), client.TunnelStart{})
	refusal(t, "start", err, errStopUnconfirmed.Code())
	if len(f.events) != 0 || !f.supervisor.State().Unresolved {
		t.Fatal(f.events, f.supervisor.State())
	}
	if err := f.supervisor.Shutdown(); !errors.Is(err, errStopUnconfirmed) || !slices.Equal(f.events, round) {
		t.Fatal(err, f.events)
	}
}

// Running asks again about a collected group, and never signals it.
func TestStateNoticesALaterEndOfALostGroup(t *testing.T) {
	f := script(t, true, nil)
	if f.supervisor.Stop() == nil {
		t.Fatal("stopped")
	}
	f.run.lost, f.events, f.answers = true, nil, []error{nil, syscall.ESRCH}
	if !f.supervisor.State().Running || f.supervisor.State().Running {
		t.Fatal("running does not follow the group")
	}
	if len(f.signals()) != 0 {
		t.Fatalf("events %q", f.events)
	}
}

// A supervisor that never started anything owns nothing, and yet a client may
// have been left: only a free lock says none was.
func TestStopAsksTheLockWhereItOwnsNothing(t *testing.T) {
	h := newHarness(t, "ready")
	var waits atomic.Int32
	after := h.supervisor.system.after
	h.supervisor.system.after = func(d time.Duration) <-chan time.Time {
		waits.Add(1)
		return after(d)
	}
	// A first run made no lock: the answer is immediate and nothing is made.
	must(t, h.supervisor.Stop())
	if waits.Load() != 0 || exists(lockFile(h.root)) {
		t.Fatalf("%d waits, a lock %t", waits.Load(), exists(lockFile(h.root)))
	}
	must(t, ensureRoots(h.root))
	held, err := tryLock(lockFile(h.root))
	must(t, err)
	defer held.Close()
	h.supervisor.limits.held = 200 * time.Millisecond
	for range 2 {
		if err := h.supervisor.Stop(); !errors.Is(err, errClientHeld) || failure.Of(err) != failure.Unknown {
			t.Fatalf("beside a client: %v", err)
		}
	}
	if h.supervisor.State() != (tunnel.State{}) || waits.Load() == 0 {
		t.Fatalf("state: %+v, %d waits", h.supervisor.State(), waits.Load())
	}
	// A client that ends while the Stop waits for it.
	h.supervisor.limits.held = 30 * time.Second
	waiting := h.waiting()
	stopped := later(h.supervisor.Stop)
	<-waiting
	must(t, held.Close())
	must(t, within(t, "stop", stopped))
}

func TestUnownedWaitsForTheLockUnderTheRoot(t *testing.T) {
	root := t.TempDir()
	must(t, Unowned(root))
	held, err := tryLock(lockFile(root))
	must(t, err)
	defer held.Close()
	stopped := later(func() error { return Unowned(root) })
	select {
	case err := <-stopped:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	must(t, held.Close())
	must(t, within(t, "stop", stopped))
}

// Held asks once: nothing where no start made the lock, and otherwise whether
// somebody holds it now.
func TestHeldSaysWhetherTheLockIsTaken(t *testing.T) {
	root := t.TempDir()
	if Held(root) || exists(lockFile(root)) {
		t.Fatal("held where no lock was ever made")
	}
	held, err := tryLock(lockFile(root))
	must(t, err)
	if !Held(root) {
		t.Fatal("a taken lock reads as free")
	}
	must(t, held.Close())
	if Held(root) || Held(root) {
		t.Fatal("a free lock reads as held, or the question keeps it")
	}
}
