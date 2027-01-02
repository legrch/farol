package lifetime

import (
	"context"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	systemclock "github.com/legrch/farol/pkg/clock"
)

func TestRetireDoesNotWaitForAStalledOpeningAndTheOpenerEndsWhatArrives(t *testing.T) {
	directory, lifetime := &working{}, &stalled{}
	entered, release := make(chan struct{}), make(chan struct{})
	shared := New(directory, profileOpens(func() (capabilityport.Profile, error) { close(entered); <-release; return lifetime, nil }), systemclock.System{}, time.Now)
	if _, err := shared.Scratch(context.Background()); err != nil {
		t.Fatal(err)
	}
	opened := make(chan error, 2)
	go func() { _, err := shared.Open(); opened <- err }()
	<-entered
	go func() { _, err := shared.Open(); opened <- err }()
	if err := retiredWithin(t, joinedAll(shared)); err != domain.ErrUnknown {
		t.Fatal("a stalled opening was not told as unknown", err)
	}
	if directory.closed[0].ClientsExited {
		t.Fatal("the scratch of an opening still under way was called joined", directory.closed)
	}
	close(release)
	for range 2 {
		if err := <-opened; err != domain.ErrUnavailable {
			t.Fatal("a lifetime that arrived after the end was handed out", err)
		}
	}
	if lifetime.closes.Load() != 1 {
		t.Fatal("the late lifetime was not ended", lifetime.closes.Load())
	}
}
