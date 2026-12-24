//go:build linux

package engine

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The desktop ends a start it no longer wants with SIGTERM and kills an engine
// that stays past its ordinary close.
const closeBound = 5 * time.Second

// departs waits for an engine that was asked to give its start up: it goes by
// itself, with status 0, and nothing it started stays. One that the signal
// ended had not come to handle it, and must not have changed a thing.
func (e *engine) departs(t *testing.T, d *disk, asked any) {
	t.Helper()
	e.ended = true
	select {
	case <-e.exited:
	case <-time.After(closeBound):
		t.Fatal(asked, ": the engine stayed")
	}
	switch {
	case e.exit == nil:
	case signalled(e.exit):
		if came := d.changes(); len(came) != 0 {
			t.Errorf("%v: the signal ended an engine that had changed %v", asked, came)
		}
	default:
		t.Errorf("%v: the engine ended with %v: %s", asked, e.exit, e.stderr)
	}
	left := make(chan struct{})
	go func() { d.served.Wait(); close(left) }()
	select {
	case <-left:
	case <-time.After(closeBound):
		t.Fatal(asked, ": a process of the engine stayed")
	}
	_ = e.input.Close()
}

// signalled is an engine that SIGTERM ended.
func signalled(exit error) bool {
	var left *exec.ExitError
	if !errors.As(exit, &left) {
		return false
	}
	status, is := left.Sys().(syscall.WaitStatus)
	return is && status.Signaled() && status.Signal() == syscall.SIGTERM
}

// changes are the recorded calls that are no opens.
func (d *disk) changes() (changed []step) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, at := range d.order {
		if at.kind != "open" {
			changed = append(changed, at)
		}
	}
	return changed
}

// used is a fixture whose profile served once, and the port over its disk.
func used(t *testing.T) (*fixture, *disk) {
	t.Helper()
	fx := newFixture(t)
	d := newDisk(t, fx)
	fx.start(t).end(t)
	return fx, d
}

// Whatever file call a start had come to, it is given up cleanly, and the start
// after it serves.
func TestAStartIsGivenUpAtAnyOfItsFileCalls(t *testing.T) {
	fx, d := used(t)
	d.arm(nil, failure{})
	e := fx.start(t)
	order, _ := d.disarm()
	e.end(t)
	asked := failure{name: "SIGTERM", then: func(thread int) {
		_ = unix.Kill(thread, unix.SIGTERM)
		// The engine's handler has this long while the call still waits.
		time.Sleep(20 * time.Millisecond)
	}}
	for _, at := range order {
		d.arm(&at, asked)
		e := fx.launch(t)
		select {
		case <-e.exited:
		case <-time.After(closeBound):
			came, reached := d.disarm()
			t.Log("recorded: ", order)
			t.Fatal(at, ": stayed; reached ", reached, "; came to ", came, e.stderr)
		}
		e.departs(t, d, at)
		if _, reached := d.disarm(); !reached {
			t.Fatal(at, ": the start did not come to it")
		}
		if t.Failed() {
			return
		}
	}
	t.Logf("given up at each of %d calls", len(order))
	after := fx.start(t)
	after.ok("computer.launch.observe", struct{}{}, "")
}

// Over a slow volume the engine leaves within a few of its calls, not after all
// of them.
func TestAStartOverASlowVolumeIsGivenUp(t *testing.T) {
	fx, d := used(t)
	d.slow = 100 * time.Millisecond
	for _, after := range []time.Duration{200 * time.Millisecond, 2 * time.Second, 6 * time.Second} {
		d.arm(nil, failure{})
		e := fx.launch(t)
		time.Sleep(after)
		asked := time.Now()
		must(t, e.command.Process.Signal(unix.SIGTERM))
		e.departs(t, d, after)
		t.Logf("asked %s into the start, the engine left %s later", after, time.Since(asked))
	}
	d.slow = 0
	fx.start(t).ok("computer.launch.observe", struct{}{}, "")
}

// A start that waits for the predecessor that holds the store is given up at
// once, and leaves the predecessor serving.
func TestAStartThatWaitsForAPredecessorIsGivenUp(t *testing.T) {
	fx := newFixture(t)
	held := fx.start(t)
	second := fx.launch(t)
	time.Sleep(500 * time.Millisecond)
	asked := time.Now()
	must(t, second.command.Process.Signal(unix.SIGTERM))
	second.ended = true
	select {
	case <-second.exited:
	case <-time.After(closeBound):
		t.Fatal("the waiting engine stayed")
	}
	if second.exit != nil {
		t.Errorf("the waiting engine ended with %v: %s", second.exit, second.stderr)
	}
	t.Logf("the waiting engine left %s later", time.Since(asked))
	_ = second.input.Close()
	held.ok("computer.launch.observe", struct{}{}, "")
}
