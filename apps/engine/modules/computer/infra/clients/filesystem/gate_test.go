package filesystem

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestSearchesOfBothPoliciesShareTheEnginesPlaces(t *testing.T) {
	policies, err := NewPolicyReaders(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacy, root := policies.LegacyRead.(*Workspace), policies.RootRead.(*Workspace)
	if legacy.searches == nil || legacy.searches != root.searches || cap(legacy.searches.places) != 8 {
		t.Fatalf("the policies' searches have places of their own: %p %p", legacy.searches, root.searches)
	}
}

func TestASearchWithoutAPlaceWaitsAsLongAsItsCallAndItsLease(t *testing.T) {
	gate := newSearchGate()
	var held []func()
	for range searchPlaces {
		leave, _, err := gate.enter(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, leave)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err := gate.enter(ctx)
	expectCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
	outlived := &searchGate{places: gate.places, lease: 2 * time.Millisecond, least: time.Millisecond}
	_, _, err = outlived.enter(context.Background())
	expectCode(t, err, "WORKSPACE_SEARCH_TIMEOUT")
	entered := make(chan error, 1)
	go func() {
		leave, end, err := gate.enter(context.Background())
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

// A search that cannot run is refused before it would take a place.
func TestARefusedSearchTakesNoPlace(t *testing.T) {
	gate := &searchGate{places: make(chan struct{}), lease: time.Hour}
	workspace := &Workspace{homeDirectory: t.TempDir(), searches: gate}
	_, err := workspace.Search(context.Background(), client.SearchRequest{Pattern: "(?<name>a)"})
	expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
}
