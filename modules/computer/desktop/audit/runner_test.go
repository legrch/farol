package audit

import (
	"context"
	"testing"
)

func TestTheWorkEndsWithItsLifetime(t *testing.T) {
	lifetime, end := context.WithCancel(context.Background())
	runner := Run(lifetime, composed(&memory{}))
	end()
	if !runner.Stop(context.Background()) {
		t.Fatal("still running")
	}
	if Run(context.Background(), composed(nil)) != nil {
		t.Fatal("work without a log")
	}
	var absent *Runner
	if !absent.Stop(context.Background()) {
		t.Fatal("nothing to stop")
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if (&Runner{cancel: func() {}, done: make(chan struct{})}).Stop(ended) {
		t.Fatal("reported stopped")
	}
}
