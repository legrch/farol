//go:build linux && amd64

package engine

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The desktop ends a start it no longer wants with SIGTERM, which the engine
// does not handle: it ends at once. Its state is then what a kill leaves, and
// these tests hold the next start to serving it.
const closeBound = 5 * time.Second

// departs waits for an engine the signal was sent to: the signal ended it, and
// nothing it started stays.
func (e *engine) departs(t *testing.T, d *disk, asked any) {
	t.Helper()
	e.ended = true
	select {
	case <-e.exited:
	case <-time.After(closeBound):
		came, reached := d.disarm()
		t.Fatal(asked, ": the engine stayed; its start came to the call: ", reached, "; its calls: ", came)
	}
	if !signalled(e.exit) {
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

// givenUp starts an engine and ends it while the call at waits.
func (d *disk) givenUp(t *testing.T, fx *fixture, at step) {
	t.Helper()
	asked := make(chan struct{})
	d.arm(&at, failure{
		name: "SIGTERM",
		then: func(thread int) {
			_ = unix.Kill(thread, unix.SIGTERM)
			close(asked)
		},
	})
	e := fx.launch(t)
	// The way to the call takes what a start takes; departs bounds the leaving.
	select {
	case <-asked:
	case <-e.exited:
	case <-time.After(answerBound):
		came, _ := d.disarm()
		t.Fatal(at, ": the start did not come to it in time; its calls: ", came)
	}
	e.departs(t, d, at)
	if _, reached := d.disarm(); !reached {
		t.Fatal(at, ": the start did not come to it")
	}
}

// served is a profile that served a first start, with published settings and an
// approved folder, and a later one: what every later start finds.
func served(t *testing.T) (*fixture, *disk, []byte) {
	t.Helper()
	fx := newFixture(t)
	d := newDisk(t, fx)
	first := fx.start(t)
	_, document := first.publish("publish-first")
	folder := filepath.Join(fx.root, "kept")
	must(t, os.MkdirAll(folder, 0o700))
	first.approve(folder, "write")
	_, document = first.publish("publish-approved")
	first.end(t)
	fx.start(t).end(t)
	return fx, d, document
}

// Whatever file call a later start had come to, it is given up, and the start
// after it serves what the profile held.
func TestAStartIsGivenUpAtAnyOfItsFileCalls(t *testing.T) {
	t.Parallel()
	fx, d, _ := served(t)
	d.arm(nil, failure{})
	e := fx.start(t)
	order, _ := d.disarm()
	e.end(t)
	for nth := 0; nth < len(order); nth += faultSample {
		at := order[nth]
		t.Run(fmt.Sprintf("%03d", nth), func(t *testing.T) {
			t.Parallel()
			fx, d, document := served(t)
			d.givenUp(t, fx, at)
			if _, found := fx.start(t).publish("publish-after"); !bytes.Equal(found, document) {
				t.Errorf("%v: the settings changed: %s", at, found)
			}
		})
	}
	t.Logf("to be given up at every %d of %d calls: %v", faultSample, len(order), order)
}

// A first start is given up like any other: the desktop asks the next one to
// create for as long as no Access Store is published, over no more than it takes
// for a profile no engine served.
func TestAFirstStartIsGivenUpAtAnyOfItsFileCalls(t *testing.T) {
	t.Parallel()
	begin := func(t *testing.T) (*fixture, *disk) {
		fx := newFixture(t)
		fx.first(t)
		return fx, newDisk(t, fx)
	}
	fx, d := begin(t)
	d.arm(nil, failure{})
	e := fx.start(t)
	order, _ := d.disarm()
	e.end(t)
	for nth := 0; nth < len(order); nth += faultSample {
		at := order[nth]
		t.Run(fmt.Sprintf("%03d", nth), func(t *testing.T) {
			t.Parallel()
			fx, d := begin(t)
			d.givenUp(t, fx, at)
			fx.recovered(t)
		})
	}
	t.Logf("to be given up at every %d of %d calls: %v", faultSample, len(order), order)
}

// Over a slow volume the engine leaves at once, whatever is still ahead of it.
func TestAStartOverASlowVolumeIsGivenUp(t *testing.T) {
	t.Parallel()
	fx, d, _ := served(t)
	d.slow.Store(int64(100 * time.Millisecond))
	for _, after := range []time.Duration{200 * time.Millisecond, 2 * time.Second, 6 * time.Second} {
		d.arm(nil, failure{})
		e := fx.launch(t)
		time.Sleep(after)
		asked := time.Now()
		must(t, e.command.Process.Signal(unix.SIGTERM))
		e.departs(t, d, after)
		t.Logf("asked %s into the start, the engine left %s later", after, time.Since(asked))
	}
	d.slow.Store(0)
	fx.start(t).ok("computer.launch.observe", struct{}{}, "")
}

// A start that waits for the predecessor that holds the store is given up at
// once, and leaves the predecessor serving.
func TestAStartThatWaitsForAPredecessorIsGivenUp(t *testing.T) {
	t.Parallel()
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
	if !signalled(second.exit) {
		t.Errorf("the waiting engine ended with %v: %s", second.exit, second.stderr)
	}
	t.Logf("the waiting engine left %s later", time.Since(asked))
	_ = second.input.Close()
	held.ok("computer.launch.observe", struct{}{}, "")
}
