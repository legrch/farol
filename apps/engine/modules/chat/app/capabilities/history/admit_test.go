package history

import (
	"context"
	"errors"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
)

func TestCapabilityAdmissionRefusals(t *testing.T) {
	scope := capabilityport.HistoryReadScope{
		ProfileID:         "profile",
		BackendGeneration: "current",
		OwnerID:           "owner",
	}
	unavailable := func(t *testing.T, l capabilityport.HistoryReadLease, err error) {
		t.Helper()
		if l != nil || err == nil || err.Error() != "chat_history_authority_unavailable" {
			t.Fatal("unavailable authority admitted a read", l, err)
		}
	}
	t.Run("after close", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { return nil }))
		if err != nil {
			t.Fatal(err)
		}
		a.Close()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("after lifetime ends", func(t *testing.T) {
		life, stop := context.WithCancel(context.Background())
		a, err := New(life, scope, new(testGate), profileRoot(func() error { return nil }))
		if err != nil {
			t.Fatal(err)
		}
		stop()
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
	})
	t.Run("nil request context", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { return nil }))
		if err != nil {
			t.Fatal(err)
		}
		l, err := a.AdmitHistoryRead(nil)
		unavailable(t, l, err)
	})
	t.Run("ended request context", func(t *testing.T) {
		a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error { return nil }))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		l, err := a.AdmitHistoryRead(ctx)
		unavailable(t, l, err)
	})
	t.Run("nil authority", func(t *testing.T) {
		var a *Capability
		l, err := a.AdmitHistoryRead(context.Background())
		unavailable(t, l, err)
		a.Close()
	})
	t.Run("qualification fails at admission", func(t *testing.T) {
		boom := errors.New("root changed")
		failing := false
		a, err := New(context.Background(), scope, new(testGate), profileRoot(func() error {
			if failing {
				return boom
			}
			return nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		failing = true
		if l, err := a.AdmitHistoryRead(context.Background()); l != nil || !errors.Is(err, boom) {
			t.Fatal("failed qualification admitted a read", l, err)
		}
	})
}
