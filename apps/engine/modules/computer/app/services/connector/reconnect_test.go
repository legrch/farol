package connector_test

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestPendingPublicationExactlyOnceAndSameOwnerReconnect(t *testing.T) {
	f := newFixture(t)
	calls := 0
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error {
		calls++
		if b != nil {
			t.Fatal("pending positive")
		}
		return nil
	}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	_, err := connector.Borrow(f.owner).Reconnect(ctx)
	refused(t, err)
	entered, release := make(chan struct{}), make(chan struct{})
	f.journal.publishHook = func() { close(entered); <-release }
	done := make(chan error, 1)
	go func() { done <- connector.Borrow(f.owner).Publish(ctx) }()
	<-entered
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error {
		if b != nil {
			t.Fatal("publishing positive")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	f.root.compose(t)
	s, err := f.root.reconnect()
	if err != nil {
		t.Fatal(err)
	}
	s2, err := f.root.reconnect()
	if err != nil || s != s2 {
		t.Fatal("issuer replaced", err)
	}
	refused(t, connector.Borrow(f.owner).Publish(ctx))
	if f.journal.publishes.Load() != 1 {
		t.Fatal("publication replay")
	}
	b := lease(t, s).Binding()
	if b.SessionID != "root-session" || b.TaskID != "root-work-scope" || b.TaskEpoch != 11 || b.TurnID != "root-correlation" {
		t.Fatal("root correlation changed", b)
	}
	if err := connector.Borrow(f.owner).WithCurrent(ctx, func(b *authority.Binding) error { b.TurnID = "provider-turn"; return nil }); err != nil {
		t.Fatal(err)
	}
	if lease(t, s).Binding() != b {
		t.Fatal("binding aliased")
	}
}
