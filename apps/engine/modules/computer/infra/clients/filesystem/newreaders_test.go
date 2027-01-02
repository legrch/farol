package filesystem

import (
	"context"
	"testing"
	"testing/synctest"
)

func TestSearchesOfBothPoliciesShareTheEnginesPlaces(t *testing.T) {
	home := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		legacy, root, err := NewReaders(home)
		if err != nil {
			t.Fatal(err)
		}
		if legacy.searches == nil || legacy.searches != root.searches {
			t.Fatalf("the policies' searches have places of their own: %p %p", legacy.searches, root.searches)
		}

		var leave func()
		for range 8 {
			if leave, _, err = legacy.searches.Enter(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		ninth := make(chan error, 1)
		go func() {
			_, _, err := root.searches.Enter(context.Background())
			ninth <- err
		}()
		synctest.Wait()
		select {
		case err := <-ninth:
			t.Fatal("a ninth search of one engine did not wait:", err)
		default:
		}

		leave()
		if err := <-ninth; err != nil {
			t.Fatal("a freed place was not given on:", err)
		}
	})
}
