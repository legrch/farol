//go:build darwin || linux

package cli

import (
	"context"
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

func terminate(t *testing.T) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
}

// One test at a time sends this process a signal.
func TestSIGTERMGivesUpAStartAndEndsAComposedOne(t *testing.T) {
	bound := 10 * time.Second
	failure, closing := errors.New("start"), errors.New("close")

	ctx, release := Abandonable(func(int) { t.Error("a start under way ended the process") })
	if err := FailedStart(ctx, failure, nil); !errors.Is(err, failure) || errors.Is(err, ErrAbandoned) {
		t.Fatal(err)
	}
	terminate(t)
	select {
	case <-ctx.Done():
	case <-time.After(bound):
		t.Fatal("the signal did not end the context")
	}
	if err := FailedStart(ctx, failure, nil); err != ErrAbandoned {
		t.Fatal(err)
	}
	if Composed(ctx) {
		t.Fatal("a start that was given up composed")
	}
	// What did not close is not left behind quietly.
	if err := FailedStart(ctx, failure, closing); !errors.Is(err, failure) || !errors.Is(err, closing) || errors.Is(err, ErrAbandoned) {
		t.Fatal(err)
	}
	release()

	left := make(chan int, 1)
	composed, release := Abandonable(func(code int) { left <- code })
	defer release()
	if !Composed(composed) {
		t.Fatal("the start was not composed")
	}
	terminate(t)
	select {
	case code := <-left:
		if code != 143 || composed.Err() != nil {
			t.Fatal(code, composed.Err())
		}
	case <-time.After(bound):
		t.Fatal("the signal did not end the process")
	}
	// A context that is no start's is left alone.
	if !Composed(context.Background()) {
		t.Fatal("a context that is no start's")
	}
}
