package profile

import (
	"context"
	"errors"
	"testing"
)

func TestReleaseJoinsTheOriginalRetirement(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	started, resume := make(chan struct{}), make(chan struct{})
	failure := errors.New("cleanup failed")
	client := &observedClient{close: func() error {
		close(started)
		<-resume
		return failure
	}}
	f.service.clients[client] = registration{purpose: handoffRead}
	done := make(chan error, 2)
	go func() { done <- f.service.release(ctx, client) }()
	<-started
	go func() { done <- f.service.release(ctx, client) }()
	close(resume)
	if <-done != failure || <-done != failure {
		t.Fatal("a release lost the cleanup failure")
	}
	if _, err := f.service.Close(ctx, CloseCommand{}); !errors.Is(err, failure) || client.closes.Load() != 1 {
		t.Fatal("Close lost the original retirement", err, client.closes.Load())
	}
}
