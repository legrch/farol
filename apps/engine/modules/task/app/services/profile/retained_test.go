package profile

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestRetainedIsACopyThatAnswersAfterCloseAndCancellation(t *testing.T) {
	f := newHandoffFixture(t)
	if _, err := f.run(t, f.scope("task"), task.Create); err != nil {
		t.Fatal(err)
	}
	got, err := f.service.Retained(context.Background(), RetainedQuery{Clients: true})
	if err != nil || len(got.Clients) != 1 || got.Clients[0] != "task" {
		t.Fatal("asked clients not copied", got, err)
	}
	if unasked, err := f.service.Retained(context.Background(), RetainedQuery{}); err != nil || unasked.Clients != nil {
		t.Fatal("copied clients nobody asked for", unasked, err)
	}
	clear(got.Clients)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.service.Close(context.Background(), CloseCommand{}); err != nil {
		t.Fatal(err)
	}
	again, err := f.service.Retained(ctx, RetainedQuery{Clients: true})
	if err != nil || !again.Closed || len(again.Clients) != 1 || again.Clients[0] != "task" || again.Tasks != 1 || again.Routes != 1 {
		t.Fatal("observation changed the lifetime", again, err)
	}
	var absent *Service
	if out, err := absent.Retained(ctx, RetainedQuery{}); out != nil || err != task.ErrUnavailable {
		t.Fatal(out, err)
	}
}
