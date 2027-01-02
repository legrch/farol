package confinement

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
)

type fencedDouble struct {
	result fence.Result
	kill   error
	ended  chan struct{}
	once   sync.Once
}

func (d *fencedDouble) Wait() (fence.Result, error) { <-d.ended; return d.result, nil }
func (d *fencedDouble) Kill() error                 { d.once.Do(func() { close(d.ended) }); return d.kill }

func fencedSpawn(t *testing.T, start func(context.Context, fence.Launch) (fencedProcess, error)) (clientport.Child, string, error) {
	t.Helper()
	config, command, s, invocation, identity := fenceFixture(t)
	s.Scratch = filepath.Join(t.TempDir(), "farol-shell-1")
	if err := os.Mkdir(s.Scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	s.ScratchIdentity, _ = processclient.LiveRootIdentity(s.Scratch)
	selected, err := prepare(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	p := selected.(*prepared)
	p.start, p.tools = start, func(context.Context) ([]fence.Pin, error) { return config.System.Tools, nil }
	child, err := selected.Spawn(context.Background(), clientport.Spawn{
		Deadline: config.Clock.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	})
	return child, s.Scratch, err
}

func TestReplacedScratchKeepsTheExitAndLeavesCleanupUnverified(t *testing.T) {
	double := &fencedDouble{
		result: ended(),
		ended:  make(chan struct{}),
	}
	c, scratch, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) {
		return double, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(scratch, scratch+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(scratch, 0700); err != nil {
		t.Fatal(err)
	}
	close(double.ended)
	out := finished(t, c)
	if !exists(scratch) || out.GroupCleanup != process.CleanupUnverified || out.Completed() != process.Exited || out.ExitCode == nil || *out.ExitCode != 0 {
		t.Fatal(out)
	}
}

func TestFencedChildKeepsTheProcessContract(t *testing.T) {
	seven := 7
	for name, test := range map[string]struct {
		result     fence.Result
		supervisor process.SupervisorState
		group      process.Cleanup
		state      process.State
		removed    bool
	}{
		"exited": {fence.Result{
			Exited:     true,
			Code:       &seven,
			Drained:    true,
			Clean:      true,
			Supervised: true,
		}, process.SupervisorExited, process.CleanupConfirmed, process.Exited, true},
		"signalled": {fence.Result{
			Exited:     true,
			Signal:     15,
			Drained:    true,
			Clean:      true,
			Supervised: true,
		}, process.SupervisorExited, process.CleanupConfirmed, process.Exited, true},
		"left": {fence.Result{
			Exited:     true,
			Code:       &seven,
			Drained:    true,
			Supervised: true,
		}, process.SupervisorUnknown, process.CleanupUnverified, process.Unknown, false},
		"undrained": {fence.Result{
			Exited:     true,
			Code:       &seven,
			Supervised: true,
		}, process.SupervisorUnknown, process.CleanupUnverified, process.Unknown, false},
		"unobserved": {fence.Result{}, process.SupervisorUnknown, process.CleanupUnverified, process.Unknown, false},
	} {
		double := &fencedDouble{
			result: test.result,
			ended:  make(chan struct{}),
		}
		child, scratch, err := fencedSpawn(t, func(_ context.Context, launch fence.Launch) (fencedProcess, error) {
			if err := launch.Check(); err != nil {
				return nil, err
			}
			_, _ = launch.Stdout.Write([]byte("out"))
			return double, nil
		})
		if err != nil {
			t.Fatal(name, err)
		}
		if out, err := child.Read(context.Background(), process.Window{}); err != nil || out.Supervisor != process.SupervisorRunning || out.Root != process.RootRunning || string(out.Stdout) != "out" {
			t.Fatal(name, out, err)
		}
		receipt, err := child.Cancel(context.Background())
		if err != nil || receipt.Status != process.CancelStatusRequested {
			t.Fatal(name, receipt, err)
		}
		if err := child.(completion).WaitForCompletion(context.Background()); err != nil {
			t.Fatal(name, err)
		}
		out, err := child.Read(context.Background(), process.Window{})
		if err != nil || out.Supervisor != test.supervisor || out.GroupCleanup != test.group || out.DescendantCleanup != process.CleanupUnverified || out.Completed() != test.state || out.ExitSignal != test.result.Signal {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
		if _, err := os.Stat(scratch); os.IsNotExist(err) != test.removed {
			t.Fatal(name, "private directory", err)
		}
	}
}

func ended() fence.Result {
	zero := 0
	return fence.Result{
		Exited:     true,
		Code:       &zero,
		Drained:    true,
		Clean:      true,
		Supervised: true,
	}
}

func observed(t *testing.T, c clientport.Child) *process.Observation {
	t.Helper()
	out, err := c.Read(context.Background(), process.Window{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestChildEndsForOneReason(t *testing.T) {
	never := func(context.Context) error { return nil }
	for name, test := range map[string]struct {
		check     func(context.Context) error
		lifetime  time.Duration
		after     time.Duration
		timedOut  bool
		lost      bool
		cancelled bool
	}{
		"deadline":           {never, time.Hour, time.Minute, true, false, true},
		"lifetime":           {never, 5 * time.Second, 5 * time.Second, false, false, true},
		"authority":          {func(context.Context) error { return errors.New("revoked") }, time.Hour, checkPeriod, false, true, true},
		"a check that hangs": {func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, time.Hour, time.Minute, true, false, true},
	} {
		synctest.Test(t, func(t *testing.T) {
			lifetime, cancel := context.WithTimeout(context.Background(), test.lifetime)
			defer cancel()
			double := &fencedDouble{
				result: ended(),
				ended:  make(chan struct{}),
			}
			c, started := newChild("process-1", ""), time.Now()
			c.own(double, lifetime, systemClock{}, clientport.Spawn{
				Deadline: started.Add(time.Minute),
				Check:    test.check,
			})
			if err := c.WaitForCompletion(context.Background()); err != nil {
				t.Fatal(name, err)
			}
			out := observed(t, c)
			if time.Since(started) != test.after || out.TimedOut != test.timedOut || out.AuthorityLost != test.lost || out.CancelRequested != test.cancelled || out.GroupCleanup != process.CleanupConfirmed {
				t.Errorf("%s: %v %+v", name, time.Since(started), out)
			}
			cancel()
			synctest.Wait()
		})
	}
}

func TestALostStopStaysUnknown(t *testing.T) {
	double := &fencedDouble{
		result: ended(),
		kill:   fence.ErrUnknown,
		ended:  make(chan struct{}),
	}
	c := newChild("process-1", "")
	c.own(double, context.Background(), systemClock{}, clientport.Spawn{
		Deadline: time.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	})
	for range 2 {
		if receipt, err := c.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusUnknown || receipt.Handle != "process-1" {
			t.Fatal(receipt, err)
		}
	}
	<-c.done
	if out := observed(t, c); out.Supervisor != process.SupervisorUnknown || out.GroupCleanup != process.CleanupUnverified || out.Completed() != process.Unknown || !out.Waited {
		t.Fatalf("%+v", out)
	}
}

func TestAStopAfterTheEndSendsNothing(t *testing.T) {
	double := &fencedDouble{
		result: ended(),
		kill:   errors.New("must not be asked"),
		ended:  make(chan struct{}),
	}
	double.once.Do(func() { close(double.ended) })
	c := newChild("process-1", "")
	c.own(double, context.Background(), systemClock{}, clientport.Spawn{
		Deadline: time.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	})
	<-c.done
	if receipt, err := c.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusAlreadyTerminal {
		t.Fatal(receipt, err)
	}
	if out := observed(t, c); out.CancelRequested || out.Completed() != process.Exited {
		t.Fatalf("%+v", out)
	}
	// The end can win while the stop is on its way.
	double = &fencedDouble{
		result: ended(),
		kill:   os.ErrProcessDone,
		ended:  make(chan struct{}),
	}
	c = newChild("process-1", "")
	c.own(double, context.Background(), systemClock{}, clientport.Spawn{
		Deadline: time.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	})
	if receipt, err := c.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusAlreadyTerminal {
		t.Fatal(receipt, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if receipt, err := c.Cancel(cancelled); receipt != nil || err == nil {
		t.Fatal(receipt, err)
	}
	if c.WaitForCompletion(cancelled) == nil {
		t.Fatal("a cancelled wait answered")
	}
}

func TestOutputIsBoundedAndRead(t *testing.T) {
	double := &fencedDouble{
		result: ended(),
		ended:  make(chan struct{}),
	}
	c := newChild("process-1", "")
	// Output can come before the start has answered.
	if n, err := (output{c, false}).Write(make([]byte, process.MaximumOutput-1)); n != process.MaximumOutput-1 || err != nil {
		t.Fatal(n, err)
	}
	c.own(double, context.Background(), systemClock{}, clientport.Spawn{
		Deadline: time.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	})
	if n, err := (output{c, true}).Write([]byte("abc")); n != 3 || err != nil {
		t.Fatal(n, err)
	}
	<-c.done
	if out := observed(t, c); !out.OutputLimitReached || !out.CancelRequested || out.StderrBytes != 1 || out.StdoutNext != process.WindowBytes {
		t.Fatalf("%v %v %v", out.OutputLimitReached, out.StderrBytes, out.StdoutNext)
	}
	out, err := c.Read(context.Background(), process.Window{
		StdoutOffset: process.MaximumOutput - 3,
		StderrOffset: 1,
	})
	if err != nil || len(out.Stdout) != 2 || len(out.Stderr) != 0 {
		t.Fatal(out, err)
	}
	if out, err := c.Read(context.Background(), process.Window{StderrOffset: 2}); out != nil || err == nil {
		t.Fatal("a window after the end")
	}
}

// Removing a large private directory takes time. The command has ended before
// it, and nothing that happens meanwhile is about the command.
func TestTheEndIsKnownBeforeTheDirectoryIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		var revoked atomic.Bool
		double := &fencedDouble{
			result: ended(),
			kill:   errors.New("must not be asked"),
			ended:  make(chan struct{}),
		}
		c := newChild("process-1", "/tmp/farol-never")
		removed := make(chan struct{})
		release := sync.OnceFunc(func() { close(removed) })
		defer func() { release(); synctest.Wait() }()
		c.remove = func(string) error { <-removed; return nil }
		c.own(double, context.Background(), systemClock{}, clientport.Spawn{
			Deadline: started.Add(time.Minute),
			Check: func(context.Context) error {
				if revoked.Load() {
					return errors.New("revoked")
				}
				return nil
			},
		})
		double.once.Do(func() { close(double.ended) })
		synctest.Wait()
		if out := observed(t, c); !out.Waited || out.ExitCode == nil || *out.ExitCode != 0 || out.Root != process.RootExited || !out.OutputDrained || out.Supervisor != process.SupervisorRunning {
			t.Fatalf("the end is not known: %+v", out)
		}
		unproven(t, c)
		revoked.Store(true)
		time.Sleep(2 * time.Minute)
		answer := make(chan process.CancelStatus, 1)
		go func() {
			receipt, err := c.Cancel(context.Background())
			if err != nil {
				t.Error(err)
			}
			answer <- receipt.Status
		}()
		synctest.Wait()
		release()
		if status := <-answer; status != process.CancelStatusAlreadyTerminal {
			t.Fatal(status)
		}
		if out := observed(t, c); out.TimedOut || out.CancelRequested || out.AuthorityLost || out.Completed() != process.Exited {
			t.Fatalf("%+v", out)
		}
	})
}

// unproven reads a command that has ended and whose end is not yet told. Nothing
// is pending of an ended command: a reader refuses that pair and answers that the
// outcome is unknown, for good.
func unproven(t *testing.T, c clientport.Child) {
	t.Helper()
	if out := observed(t, c); out.Root != process.RootExited || out.Supervisor != process.SupervisorRunning ||
		out.GroupCleanup != process.CleanupUnverified || out.DescendantCleanup != process.CleanupUnverified {
		t.Fatalf("an ended command with a cleanup pending: %s %s, group %s, descendants %s",
			out.Root, out.Supervisor, out.GroupCleanup, out.DescendantCleanup)
	}
}

// slowStop is a command that ended by itself and whose stop has not answered.
type slowStop struct {
	fencedDouble
	answer chan struct{}
}

func (d *slowStop) Kill() error { <-d.answer; return os.ErrProcessDone }

func TestAnEndThatWaitsForItsStopHasNothingPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		double := &slowStop{
			fencedDouble: fencedDouble{
				result: ended(),
				ended:  make(chan struct{}),
			},
			answer: make(chan struct{}),
		}
		release := sync.OnceFunc(func() { close(double.answer) })
		defer func() { release(); synctest.Wait() }()
		c := newChild("process-1", "")
		c.own(double, context.Background(), systemClock{}, clientport.Spawn{
			Deadline: time.Now(),
			Check:    func(context.Context) error { return nil },
		})
		synctest.Wait()
		close(double.ended)
		synctest.Wait()
		unproven(t, c)
		release()
		if err := c.WaitForCompletion(context.Background()); err != nil {
			t.Fatal(err)
		}
		if out := observed(t, c); out.Completed() != process.Exited {
			t.Fatalf("%+v", out)
		}
	})
}

// The command ended by itself while the stop was on its way.
func TestAStopThatCameTooLateIsNoCancellation(t *testing.T) {
	for name, request := range map[string]clientport.Spawn{
		"deadline": {Deadline: time.Now(), Check: func(context.Context) error { return nil }},
		"authority": {
			Deadline: time.Now().Add(time.Minute),
			Check:    func(context.Context) error { return errors.New("revoked") },
		},
	} {
		result := ended()
		result.Left = true
		double := &fencedDouble{
			result: result,
			kill:   os.ErrProcessDone,
			ended:  make(chan struct{}),
		}
		c := newChild("process-1", "")
		c.own(double, context.Background(), systemClock{}, request)
		<-c.done
		if out := observed(t, c); out.CancelRequested || out.TimedOut || out.AuthorityLost || !out.EndedLeftRunning || out.Completed() != process.Exited {
			t.Fatalf("%s: %+v", name, out)
		}
	}
}
