package scan

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/tests/support/rootfixture"
)

func TestASearchWithoutAPlaceWaitsAsLongAsItsCallAndItsLease(t *testing.T) {
	gate := NewGate(Places, authority.OrdinaryExecutionLifetime, Least)
	var held []func()
	for range Places {
		leave, _, err := gate.Enter(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, leave)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := gate.Enter(ctx)
	rootfixture.Code(t, err, "WORKSPACE_REQUEST_CANCELLED")
	outlived := &Gate{
		places: gate.places,
		lease:  2 * time.Millisecond,
		least:  time.Millisecond,
	}
	_, _, err = outlived.Enter(context.Background())
	rootfixture.Code(t, err, "WORKSPACE_SEARCH_TIMEOUT")
	entered := make(chan error, 1)
	go func() {
		leave, end, err := gate.Enter(context.Background())
		if err == nil {
			leave()
			// The lease runs from before the wait.
			if left := time.Until(end); left > authority.OrdinaryExecutionLifetime-20*time.Millisecond {
				err = fmt.Errorf("a waited lease still has %s", left)
			}
		}
		entered <- err
	}()
	select {
	case err := <-entered:
		t.Fatal("a ninth place was given:", err)
	case <-time.After(20 * time.Millisecond):
	}
	held[0]()
	if err := <-entered; err != nil {
		t.Fatal(err)
	}
}
