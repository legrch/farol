package update

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/release/app/port"
)

func TestCloseRetainsCompletedDownloadAndDrainsOnce(t *testing.T) {
	s, r, _ := fixture()
	initialize(t, s)
	entered, release, retaining, retained, done := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	r.download = func(context.Context) (*port.Archive, error) { close(entered); <-release; a := staged(); return &a, nil }
	r.retain = func(port.Archive) error { close(retaining); <-retained; return nil }
	go func() { s.Check(context.Background(), CheckRequest{}); close(done) }()
	wait(t, entered)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if response, err := s.Close(ctx, CloseRequest{}); response != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("unconfirmed drain reported success")
	}
	closed := make(chan struct{})
	go func() { s.Close(context.Background(), CloseRequest{}); close(closed) }()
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
	s.Apply(context.Background(), ApplyRequest{})
	if r.count("retain") != 1 || r.count("cancel") != 1 || r.count("apply") != 0 || snapshot(t, s).Phase == "ready" {
		t.Fatalf("close effects %v", r.trace())
	}
}
