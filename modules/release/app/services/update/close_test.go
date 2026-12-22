package update

import (
	"context"
	"errors"
	"github.com/legrch/farol/modules/release/app/ports/client"
	"testing"
)

func TestCloseRetainsCompletedDownloadAndDrainsOnce(t *testing.T) {
	s, r, _ := fixture()
	initialize(t, s)
	entered, release, retaining, retained, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.download = func(context.Context) (*client.Archive, error) {
		close(entered)
		<-release
		a := staged()
		return &a, nil
	}
	r.retain = func(client.Archive) error { close(retaining); <-retained; return nil }
	go func() { s.Check(context.Background(), CheckCommand{}); close(done) }()
	wait(t, entered)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if response, err := s.Close(ctx, CloseCommand{}); response != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("unconfirmed drain reported success")
	}
	closed := make(chan struct{})
	go func() { s.Close(context.Background(), CloseCommand{}); close(closed) }()
	select {
	case <-closed:
		t.Fatal("drained before download")
	default:
	}
	close(release)
	wait(t, retaining)
	select {
	case <-closed:
		t.Fatal("drained before retention")
	default:
	}
	close(retained)
	wait(t, done)
	wait(t, closed)
	check(t, s, true)
	s.Apply(context.Background(), ApplyCommand{})
	if r.count("retain") != 1 || r.count("cancel") != 1 || r.count("apply") != 0 || snapshot(t, s).Phase == "ready" {
		t.Fatalf("close effects %v", r.trace())
	}
}
