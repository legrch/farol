package helperchannels

import (
	"context"
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Close failures below are deterministic lost-result seams after an actual
// successful close. They are not physically induced native Close failures.
func TestSuccessfulStreamsRejectUnconfirmedCleanup(t *testing.T) {
	for _, kind := range []string{"ack", "continue", "request"} {
		t.Run(kind, func(t *testing.T) {
			input, producer := pipe(t)
			_, ack := pipe(t)
			var owner *owned
			var run func() ([]byte, error)
			var close func() error
			until := time.Now().Add(time.Second)
			if kind == "request" {
				r := takeRequest(t, input)
				owner, close = r.state.input, r.Close
				run = func() ([]byte, error) { return r.Read(context.Background(), until) }
			} else {
				c := take(t, ack, input)
				close = c.Close
				if kind == "ack" {
					owner = c.state.ack
					run = func() ([]byte, error) { return nil, c.Emit(context.Background(), until, []byte("ack")) }
				} else {
					owner = c.state.continuation
					run = func() ([]byte, error) { return c.AwaitContinue(context.Background(), until) }
				}
			}
			if _, err := producer.Write([]byte("complete")); err != nil {
				t.Fatal(err)
			}
			if err := producer.Close(); err != nil {
				t.Fatal(err)
			}
			cause := &os.PathError{Op: "close", Path: "/private/CLEANUP-CANARY", Err: unix.EIO}
			calls := 0
			owner.closeFile = func() error { calls++; return errors.Join(owner.file.Close(), cause) }
			data, err := run()
			f := checkCause(t, err, cause)
			if data != nil || !f.CleanupUnconfirmed || calls != 1 {
				t.Fatal("unconfirmed cleanup returned success/data or retried")
			}
			if close() != err || close() != err || calls != 1 {
				t.Fatal("Close did not retain the exact terminal cleanup failure")
			}
		})
	}
}

func TestCloseRetainsBothOwnersAndConstructorCauses(t *testing.T) {
	_, ack := pipe(t)
	cont, _ := pipe(t)
	c := take(t, ack, cont)
	a, b := errors.New("ACK-CANARY"), errors.New("CONT-CANARY")
	ackCloses, contCloses := 0, 0
	c.state.ack.closeFile = func() error { ackCloses++; return errors.Join(ack.Close(), a) }
	c.state.continuation.closeFile = func() error { contCloses++; return errors.Join(cont.Close(), b) }
	err := c.Close()
	f := checkCause(t, err, a, b)
	if !f.Uncertain || !f.CleanupUnconfirmed || c.Close() != err || ackCloses != 1 || contCloses != 1 {
		t.Fatal("dual cleanup provenance lost or close repeated")
	}
	_, used := pipe(t)
	if err := used.Close(); err != nil {
		t.Fatal(err)
	}
	_, err = Take(used, nil)
	f = checkCause(t, err, os.ErrClosed)
	if !f.Uncertain || !f.CleanupUnconfirmed {
		t.Fatal("constructor cleared cleanup uncertainty")
	}
	_, err = TakeRequest(used)
	checkCause(t, err, os.ErrClosed)
}

func TestGuardKeepsConcurrentCancellationAndAbsoluteDeadline(t *testing.T) {
	op := causeStream(t, "request")
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("CANCEL-CANARY")
	cancel(cause)
	data, err := op.run(ctx, time.Now().Add(-time.Second))
	checkCause(t, err, cause, context.Canceled, context.DeadlineExceeded)
	if data != nil || !errors.Is(op.retry(), err) {
		t.Fatal("bounds failure returned bytes or renewed its attempt")
	}
}

func TestJoinedFailureRetainsOriginalUncertainty(t *testing.T) {
	cause := errors.New("CLEANUP-CANARY")
	prior := cleanupFailure("ack_close", true, nil, cause)
	err := failure("continue_read", false, errors.Join(errors.New("NATIVE-CANARY"), prior))
	f := checkCause(t, err, prior, cause)
	if !f.Uncertain || !f.CleanupUnconfirmed {
		t.Fatal("joined cause cleared original uncertainty")
	}
}

func TestClosePreservesOtherChannelPrimaryFailure(t *testing.T) {
	for _, failingClose := range []string{"ack", "continue"} {
		t.Run(failingClose, func(t *testing.T) {
			_, ack := pipe(t)
			cont, _ := pipe(t)
			c := take(t, ack, cont)
			a, b, cleanup := errors.New("ACK-NATIVE-CANARY"), errors.New("CONT-NATIVE-CANARY"), errors.New("CLEANUP-CANARY")
			c.state.ack.write = func(int, []byte) (int, error) { return 0, a }
			c.state.continuation.read = func(int, []byte) (int, error) { return 0, b }
			owner := c.state.ack
			if failingClose == "continue" {
				owner = c.state.continuation
			}
			owner.closeFile = func() error { return errors.Join(owner.file.Close(), cleanup) }
			until := time.Now().Add(time.Second)
			ackErr := c.Emit(context.Background(), until, []byte("ack"))
			_, contErr := c.AwaitContinue(context.Background(), until)
			err := c.Close()
			checkCause(t, err, ackErr, contErr, a, b, cleanup)
		})
	}
}

type causeRaw struct {
	syscall.RawConn
	after func() error
}

func (r causeRaw) Control(fn func(uintptr)) error {
	err := r.RawConn.Control(fn)
	return errors.Join(err, r.after())
}

// Moving only this private fixture boundary makes timer-delivery lag
// deterministic. No production clock, environment or runtime knob is changed.
type causeDeadline struct {
	context.Context
	at *time.Time
}

func (c causeDeadline) Deadline() (time.Time, bool) { return *c.at, true }

type causeOperation struct {
	owner *owned
	run   func(context.Context, time.Time) ([]byte, error)
	retry func() error
	close func() error
}

func causeStream(t *testing.T, kind string) causeOperation {
	t.Helper()
	if kind == "request" {
		input, _ := pipe(t)
		r := takeRequest(t, input)
		copy := *r
		return causeOperation{r.state.input, r.Read, func() error { _, err := copy.Read(context.Background(), time.Now().Add(time.Second)); return err }, copy.Close}
	}
	_, ack := pipe(t)
	input, _ := pipe(t)
	c := take(t, ack, input)
	copy := *c
	if kind == "ack" {
		return causeOperation{c.state.ack, func(ctx context.Context, until time.Time) ([]byte, error) {
			return nil, c.Emit(ctx, until, []byte("ack"))
		}, func() error { return copy.Emit(context.Background(), time.Now().Add(time.Second), []byte("retry")) }, copy.Close}
	}
	return causeOperation{c.state.continuation, c.AwaitContinue, func() error {
		_, err := copy.AwaitContinue(context.Background(), time.Now().Add(time.Second))
		return err
	}, copy.Close}
}

func checkCause(t *testing.T, err error, causes ...error) *Failure {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("unclassified failure: %v", err)
	}
	for _, cause := range causes {
		if !errors.Is(err, cause) {
			t.Fatalf("lost original cause %T behind %s", cause, err)
		}
	}
	if strings.Contains(err.Error(), "CANARY") || strings.Contains(err.Error(), "/private/") {
		t.Fatal("private cause entered closed text")
	}
	return f
}

func TestNativeCancellationAndCleanupCauses(t *testing.T) {
	for _, kind := range []string{"ack", "continue", "request"} {
		for _, boundary := range []string{"native", "control", "both"} {
			for _, late := range []bool{false, true} {
				t.Run(kind+"/"+boundary+"/late="+map[bool]string{true: "yes", false: "no"}[late], func(t *testing.T) {
					op := causeStream(t, kind)
					nativeErr := &os.PathError{Op: "native", Path: "/private/NATIVE-CANARY", Err: unix.EIO}
					controlErr := errors.New("CONTROL-CANARY")
					cleanupErr := &os.PathError{Op: "close", Path: "/private/CLEANUP-CANARY", Err: unix.EBADF}
					cancelCause := errors.New("CANCEL-CANARY")
					base, cancel := context.WithCancelCause(context.Background())
					defer cancel(nil)
					at := time.Now().Add(time.Hour)
					var ctx context.Context = base
					if late {
						ctx = causeDeadline{base, &at}
					}
					trigger := func() {
						if late {
							at = time.Now().Add(-time.Second)
						} else {
							cancel(cancelCause)
						}
					}
					calls, closes := 0, 0
					ioFault := func(int, []byte) (int, error) {
						calls++
						if boundary == "control" {
							return 0, unix.EAGAIN
						}
						trigger()
						return 0, nativeErr
					}
					op.owner.read, op.owner.write = ioFault, ioFault
					if boundary != "native" {
						op.owner.raw = causeRaw{op.owner.raw, func() error { trigger(); return controlErr }}
					}
					op.owner.closeFile = func() error { closes++; return errors.Join(op.owner.file.Close(), cleanupErr) }
					data, err := op.run(ctx, time.Now().Add(time.Minute))
					f := checkCause(t, err, cleanupErr)
					if boundary != "control" {
						checkCause(t, err, nativeErr, unix.EIO)
						var exact *os.PathError
						if !errors.As(err, &exact) || exact != nativeErr {
							t.Fatal("original typed native error replaced")
						}
					}
					if boundary != "native" {
						checkCause(t, err, controlErr)
					}
					if late {
						checkCause(t, err, context.DeadlineExceeded)
					} else {
						checkCause(t, err, context.Canceled, cancelCause)
					}
					if data != nil || !f.CleanupUnconfirmed || f.Uncertain != (kind == "ack") {
						t.Fatal("cleanup accepted bytes or lost uncertainty classification")
					}
					if !errors.Is(op.retry(), err) || op.close() != err || op.close() != err {
						t.Fatal("copy/reuse/Close lost terminal error")
					}
					if calls != 1 || closes != 1 {
						t.Fatalf("renewed attempt or repeated close: IO=%d close=%d", calls, closes)
					}
				})
			}
		}
	}
}

func TestConfigurePreservesSyscallAndControlCauses(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "regular")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	raw, err := file.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	controlErr := &os.PathError{Op: "control", Path: "/private/CONTROL-CANARY", Err: unix.EIO}
	o := &owned{file: file, connect: func() (syscall.RawConn, error) { return causeRaw{raw, func() error { return controlErr }}, nil }}
	err = configure(o, false)
	if !errors.Is(err, controlErr) || !errors.Is(err, unix.EINVAL) {
		t.Fatal("configure discarded one native boundary cause")
	}
	connectErr := errors.New("CONNECT-CANARY")
	o.connect = func() (syscall.RawConn, error) { return nil, connectErr }
	if !errors.Is(configure(o, false), connectErr) {
		t.Fatal("SyscallConn cause lost")
	}
}

func TestNativeFailureRetainedAfterSuccessfulCleanup(t *testing.T) {
	for _, kind := range []string{"ack", "continue", "request"} {
		t.Run(kind, func(t *testing.T) {
			op := causeStream(t, kind)
			cause := &os.PathError{Op: "native", Path: "/private/NATIVE-CANARY", Err: unix.EIO}
			calls, closes := 0, 0
			fault := func(int, []byte) (int, error) { calls++; return 0, cause }
			op.owner.read, op.owner.write = fault, fault
			op.owner.closeFile = func() error { closes++; return op.owner.file.Close() }
			data, err := op.run(context.Background(), time.Now().Add(time.Second))
			f := checkCause(t, err, cause)
			if data != nil || f.CleanupUnconfirmed || f.Uncertain {
				t.Fatal("native observation failure misclassified")
			}
			if !errors.Is(op.retry(), err) || op.close() != err || op.close() != err || calls != 1 || closes != 1 {
				t.Fatal("terminal native error or one-shot custody lost")
			}
		})
	}
}

func TestPanicPreservesOwnedCleanup(t *testing.T) {
	for _, kind := range []string{"ack", "continue", "request"} {
		t.Run(kind, func(t *testing.T) {
			op := causeStream(t, kind)
			fault := func(int, []byte) (int, error) { panic("private fixture panic") }
			op.owner.read, op.owner.write = fault, fault
			closes := 0
			op.owner.closeFile = func() error { closes++; return op.owner.file.Close() }
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("panic not propagated")
					}
				}()
				_, _ = op.run(context.Background(), time.Now().Add(time.Second))
			}()
			if closes != 1 {
				t.Fatal("panic skipped owned cleanup")
			}
			if op.retry() == nil {
				t.Fatal("panic renewed consumed attempt")
			}
			_ = op.close()
			if closes != 1 {
				t.Fatal("Close repeated panic cleanup")
			}
		})
	}
}
