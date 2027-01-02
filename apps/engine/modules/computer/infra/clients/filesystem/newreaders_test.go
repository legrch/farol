package filesystem

import (
	"context"
	"testing"
)

func TestSearchesOfBothPoliciesShareTheEnginesPlaces(t *testing.T) {
	legacy, root, err := NewReaders(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if legacy.searches == nil || legacy.searches != root.searches {
		t.Fatalf("the policies' searches have places of their own: %p %p", legacy.searches, root.searches)
	}
	for range 8 {
		if _, _, err := legacy.searches.Enter(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := root.searches.Enter(cancelled); err == nil {
		t.Fatal("a ninth search of one engine found a place")
	}
}
