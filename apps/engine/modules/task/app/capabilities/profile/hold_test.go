package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestHoldLetsOneInAndGivesUpWithItsCall(t *testing.T) {
	f := newHandoffFixture(t)
	release, err := f.profile.Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	if f.profile.TryHold(ctx) != nil {
		t.Fatal("entered beside another without a wait")
	}
	waited := make(chan error, 1)
	go func() { _, err := f.profile.Hold(ctx); waited <- err }()
	cancel()
	if err := <-waited; err != task.ErrUnavailable {
		t.Fatal("entered beside another", err)
	}
	release()
	if release = f.profile.TryHold(context.Background()); release == nil {
		t.Fatal("still held after the release")
	}
	release()
	if release, err = f.profile.Hold(context.Background()); err != nil {
		t.Fatal(err)
	}
	release()
}
