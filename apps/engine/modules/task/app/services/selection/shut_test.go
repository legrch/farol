package selection

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A shut read takes no first call, and one already opening is waited for.
func TestShutTakesNoMoreReadsAndJoinsTheOpeningUnderWay(t *testing.T) {
	shutting := func(s *Service) error {
		_, err := s.Shut(context.Background(), ShutCommand{})
		return err
	}
	untouched := newFixture(t)
	if err := shutting(untouched.service); err != nil {
		t.Fatal(err)
	}
	out, err := untouched.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if _, err := untouched.close(); err != nil || untouched.profiles.opens.Load() != 0 || !untouched.directory.joins.OriginalClientExit {
		t.Fatal("a shut read opened something or could not be closed", err)
	}
	f := newFixture(t)
	f.block()
	read := make(chan error, 1)
	go func() { _, err := f.read(context.Background()); read <- err }()
	await(t, f.profiles.entered)
	shut := make(chan struct{})
	var unjoined error
	go func() { unjoined = shutting(f.service); close(shut) }()
	select {
	case <-shut:
		t.Fatal("the opening under way was not waited for")
	case <-time.After(50 * time.Millisecond):
	}
	f.release()
	await(t, shut)
	if unjoined != nil {
		t.Fatal(unjoined)
	}
	if err := <-read; err != nil {
		t.Fatal("the read that was under way was cut", err)
	}
	out, err = f.read(context.Background())
	refused(t, out, err, task.ErrUnavailable)
	if _, err := f.close(); err != nil {
		t.Fatal(err)
	}
	var unselected *Service
	if err := shutting(unselected); err != nil {
		t.Fatal(err)
	}
}
