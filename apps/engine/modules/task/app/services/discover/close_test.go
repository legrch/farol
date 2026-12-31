package discover

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// unlisted lists no directory until it is let go, whatever its search does.
type unlisted struct {
	*recorded
	entered, release chan struct{}
	listed           *atomic.Int32
}

func (s unlisted) Versions(string) []string {
	if s.listed.Add(1) == 1 {
		close(s.entered)
	}
	<-s.release
	return nil
}

func closing(t *testing.T, s *Service, ctx context.Context) error {
	t.Helper()
	out := make(chan error, 1)
	go func() {
		_, err := s.Close(ctx, CloseCommand{})
		out <- err
	}()
	select {
	case err := <-out:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not answer")
		return nil
	}
}

func TestCloseWaitsForEveryReadWithinItsBound(t *testing.T) {
	ended, stop := context.WithCancel(context.Background())
	stop()
	for name, gaveUp := range map[string]bool{"a read a search waits for": false, "a read a search gave up": true} {
		files := unlisted{&recorded{read: map[string]int{}}, make(chan struct{}), make(chan struct{}), new(atomic.Int32)}
		s := New(Dependencies{Places: codex.Places{Listings: []codex.Listing{{Directory: "/versions"}}}, Files: files,
			Signatures: files, WithTimeout: context.WithTimeout})
		caller, leave := context.WithCancel(context.Background())
		searched := make(chan *DiscoverResult, 1)
		go func() {
			result, _ := s.Discover(caller, DiscoverQuery{})
			searched <- result
		}()
		<-files.entered
		if gaveUp {
			leave()
			<-searched
		}
		for range 2 {
			if err := closing(t, s, ended); err != task.ErrUnknown {
				close(files.release)
				t.Fatal(name, err)
			}
		}
		if !gaveUp {
			// Close cut the search, which did not wait for the read.
			select {
			case <-searched:
			case <-time.After(2 * time.Second):
				close(files.release)
				t.Fatal(name, "the search still waits")
			}
		}
		later, err := s.Discover(context.Background(), DiscoverQuery{})
		if err != nil || !later.Incomplete || len(later.Candidates) != 0 || files.listed.Load() != 1 {
			t.Error(name, "read after Close", later, err, files.listed.Load())
		}
		close(files.release)
		if err := closing(t, s, context.Background()); err != nil {
			t.Error(name, err)
		}
		leave()
	}
}

func TestCloseOfAServiceThatDidNothingReturnsAtOnce(t *testing.T) {
	ended, stop := context.WithCancel(context.Background())
	stop()
	s := New(Dependencies{})
	for range 2 {
		if err := closing(t, s, ended); err != nil {
			t.Fatal(err)
		}
	}
}
