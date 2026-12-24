package filesystem

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/ports/store"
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
		leave, err := gate.enter(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, leave)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := gate.enter(ctx)
	expectCode(t, err, "WORKSPACE_REQUEST_CANCELLED")
	outlived := &searchGate{places: gate.places, wait: time.Millisecond}
	_, err = outlived.enter(context.Background())
	expectCode(t, err, "WORKSPACE_SEARCH_TIMEOUT")
	entered := make(chan error, 1)
	go func() {
		leave, err := gate.enter(context.Background())
		if err == nil {
			leave()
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
	gate := &searchGate{places: make(chan struct{}), wait: time.Hour}
	workspace := &Workspace{homeDirectory: t.TempDir(), searches: gate}
	_, err := workspace.Search(context.Background(), store.SearchRequest{Pattern: "(?<name>a)"})
	expectCode(t, err, "WORKSPACE_INVALID_REQUEST")
}
